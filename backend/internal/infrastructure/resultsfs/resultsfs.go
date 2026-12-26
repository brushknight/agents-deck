// Package resultsfs reads an agent's results on the machine that runs it:
// its folder's git state, the diff against the last commit, and one file
// from the folder. Nothing outside the folder is read: a path is checked
// (results.CleanPath), and a link that leads out of the folder, or to a
// file that may hold a secret, is refused once it is resolved.
//
// git runs with what could run a program of the repository's own turned
// off (fsmonitor, hooks, external diff and textconv), and without taking
// the index lock, so reading results never changes the folder.
package resultsfs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// Reader reads results with Git (the git program; "" is "git" on PATH).
type Reader struct {
	Git string
	// Timeout bounds each git run (0: 10 seconds).
	Timeout time.Duration
}

// The errors a read gives (ports/out/results).
var (
	ErrNoFolder = port.ErrNoFolder
	ErrNotFile  = port.ErrNotFile
	ErrTooBig   = port.ErrTooBig
)

func (r Reader) git() string {
	if r.Git == "" {
		return "git"
	}
	return r.Git
}

// run runs git in dir and gives at most max bytes of its output (cut true
// when there was more).
func (r Reader) run(ctx context.Context, dir string, max int, args ...string) (out []byte, cut bool, err error) {
	t := r.Timeout
	if t == 0 {
		t = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	full := append([]string{"-C", dir,
		"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "diff.external=",
		"-c", "core.quotePath=false", "-c", "color.ui=false"}, args...)
	cmd := exec.CommandContext(ctx, r.git(), full...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	proc.Tidy(cmd)
	var errb bytes.Buffer
	cmd.Stderr = &limitWriter{w: &errb, n: 4096}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	out, _ = io.ReadAll(io.LimitReader(pipe, int64(max)+1))
	if len(out) > max {
		out, cut = out[:max], true
		_ = cmd.Process.Kill()
		_, _ = io.Copy(io.Discard, pipe)
	}
	err = cmd.Wait()
	if cut {
		err = nil
	}
	if err != nil {
		return out, cut, fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out, cut, nil
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// folder is dir resolved (links followed), or ErrNoFolder.
func folder(dir string) (string, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return "", ErrNoFolder
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", ErrNoFolder
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return "", ErrNoFolder
	}
	return root, nil
}

// Summary is dir's git state: whether it is in a repository, its branch,
// last commit and the files changed against it (inside dir only, relative
// to it), at most results.MaxChanged of them.
func (r Reader) Summary(ctx context.Context, dir string) (results.Summary, error) {
	root, err := folder(dir)
	if err != nil {
		return results.Summary{}, err
	}
	s := results.Summary{Folder: dir, Changed: []results.Change{}}
	prefix, _, err := r.run(ctx, root, 4096, "rev-parse", "--show-prefix")
	if err != nil {
		return s, nil // not in a repository: nothing more to say
	}
	s.Git = true
	pre := strings.TrimSpace(string(prefix))
	if b, _, err := r.run(ctx, root, 512, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		s.Branch = strings.TrimSpace(string(b))
	}
	if h, _, err := r.run(ctx, root, 128, "rev-parse", "--short", "HEAD"); err == nil {
		s.Head = strings.TrimSpace(string(h))
	}
	raw, _, err := r.run(ctx, root, 4<<20, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return s, err
	}
	s.Changed, s.More = changes(raw, pre)
	return s, nil
}

// changes reads git status --porcelain=v1 -z: the files under prefix, with
// it taken off.
func changes(raw []byte, prefix string) ([]results.Change, int) {
	out, more := []results.Change{}, 0
	parts := strings.Split(string(raw), "\x00")
	for i := 0; i < len(parts); i++ {
		e := parts[i]
		if len(e) < 4 {
			continue
		}
		x, y, p := e[0], e[1], e[3:]
		if x == 'R' || x == 'C' {
			i++ // the old name follows
		}
		rel, ok := strings.CutPrefix(p, prefix)
		if !ok || rel == "" {
			continue
		}
		if len(out) == results.MaxChanged {
			more++
			continue
		}
		out = append(out, results.Change{Path: rel, Status: status(x, y)})
	}
	return out, more
}

func status(x, y byte) string {
	switch {
	case x == '?':
		return "untracked"
	case x == 'R' || y == 'R':
		return "renamed"
	case x == 'A':
		return "added"
	case x == 'D' || y == 'D':
		return "deleted"
	default:
		return "modified"
	}
}

// emptyTree is git's tree with nothing in it: the diff of a repository with
// no commit yet is against it.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// Diff is dir's changes against its last commit (inside dir only, paths
// relative to it), cut at results.MaxDiff. Untracked files aren't in it
// (the summary lists them).
func (r Reader) Diff(ctx context.Context, dir string) (results.Diff, error) {
	root, err := folder(dir)
	if err != nil {
		return results.Diff{}, err
	}
	if _, _, err := r.run(ctx, root, 4096, "rev-parse", "--show-prefix"); err != nil {
		return results.Diff{}, port.ErrNoRepo
	}
	base := "HEAD"
	if _, _, err := r.run(ctx, root, 128, "rev-parse", "-q", "--verify", "HEAD"); err != nil {
		base = emptyTree
	}
	out, cut, err := r.run(ctx, root, results.MaxDiff, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--relative", base, "--", ".")
	if err != nil {
		return results.Diff{}, err
	}
	return results.Diff{Text: string(out), Cut: cut}, nil
}

// File reads rel (results.CleanPath) from dir: a regular file inside it,
// links followed only while they stay inside, at most results.MaxFile.
func (r Reader) File(dir, rel string) (results.File, error) {
	p, err := results.CleanPath(rel)
	if err != nil {
		return results.File{}, err
	}
	root, err := folder(dir)
	if err != nil {
		return results.File{}, err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(p)))
	if err != nil {
		return results.File{}, ErrNotFile
	}
	inside, err := filepath.Rel(root, target)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
		return results.File{}, ErrNotFile // a link out of the folder
	}
	if results.Secret(filepath.ToSlash(inside)) {
		return results.File{}, results.ErrSecret // a link to one inside it
	}
	// Only a regular file is opened: opening a pipe would wait for a writer.
	if st, err := os.Lstat(target); err != nil || !st.Mode().IsRegular() {
		return results.File{}, ErrNotFile
	}
	// Opened through os.Root, which follows no link out of the folder: a
	// link swapped in since the check above still can't lead out.
	fr, err := os.OpenRoot(root)
	if err != nil {
		return results.File{}, ErrNoFolder
	}
	defer fr.Close()
	f, err := fr.Open(inside)
	if err != nil {
		return results.File{}, ErrNotFile
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return results.File{}, ErrNotFile
	}
	if st.Size() > results.MaxFile {
		return results.File{}, ErrTooBig
	}
	data, err := io.ReadAll(io.LimitReader(f, results.MaxFile+1))
	if err != nil {
		return results.File{}, err
	}
	if len(data) > results.MaxFile {
		return results.File{}, ErrTooBig
	}
	return results.File{Path: p, Size: int64(len(data)), Data: data}, nil
}
