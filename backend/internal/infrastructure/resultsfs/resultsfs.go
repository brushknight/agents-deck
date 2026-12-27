// Package resultsfs reads an agent's results on the machine that runs it:
// its folder's git state, the diff against the last commit, and one file
// from the folder. Nothing outside the folder is read: a path is checked
// (results.CleanPath), and a link that leads out of the folder, or to a
// file that may hold a secret, is refused once it is resolved.
//
// git runs on a private git folder of this program's (safeGit): a config
// with only a few plain keys copied from the repository's, its objects read
// where they are, a copy of its index and HEAD as a commit id. No filter,
// diff driver, hook, helper, remote or attribute of the repository's is
// there to run, submodules are left out and no lock is taken, so reading
// results runs nothing of the repository's and never changes the folder. The diff
// leaves out files that may hold a secret. A folder that is the home folder
// or the disk's root gives no files and no diff.
package resultsfs

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
)

// Reader reads results with Git (the git program; "" is "git" on PATH).
type Reader struct {
	Git string
	// Home is the home folder a folder may not be, nor be above ("": the
	// user's).
	Home string
	// Timeout bounds each git run (0: 10 seconds).
	Timeout time.Duration
}

// The errors a read gives (ports/out/results).
var (
	ErrNoFolder = port.ErrNoFolder
	ErrNotFile  = port.ErrNotFile
	ErrTooBig   = port.ErrTooBig
	ErrTooWide  = port.ErrTooWide
)

func (r Reader) git() string {
	if r.Git == "" {
		return "git"
	}
	return r.Git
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

// notTooWide: root is neither the disk's root nor the home folder, nor
// above it (ErrTooWide): files and a diff are read from an agent's own
// folder, not from everything.
func (r Reader) notTooWide(root string) error {
	home := r.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if filepath.Dir(root) == root {
		return ErrTooWide // the disk's root
	}
	if home == "" {
		return nil
	}
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	rel, err := filepath.Rel(root, home)
	if err == nil && (rel == "." || !strings.HasPrefix(rel, "..")) {
		return ErrTooWide // home, or a folder above it
	}
	return nil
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
	g, ok, err := r.safe(ctx, root)
	if !ok {
		return s, nil // not in a repository: nothing more to say
	}
	s.Git = true
	if err != nil {
		return s, err
	}
	defer g.close()
	s.Branch = g.branch
	if g.head != "" {
		if h, _, err := g.run(ctx, 128, "rev-parse", "--short", g.head); err == nil {
			s.Head = strings.TrimSpace(string(h))
		}
	}
	raw, _, err := g.run(ctx, 4<<20, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=all", "--", ".")
	if err != nil {
		return s, err
	}
	// The index was checked already; the names status gives are, again.
	parts := strings.Split(string(raw), "\x00")
	for i := 0; i < len(parts); i++ {
		e := parts[i]
		if e == "" {
			continue
		}
		if len(e) < 4 || !safePath(e[3:]) {
			return s, port.ErrUnsafeRepo
		}
		if e[0] == 'R' || e[0] == 'C' {
			if i++; i < len(parts) && !safePath(parts[i]) { // the old name
				return s, port.ErrUnsafeRepo
			}
		}
	}
	s.Changed, s.More = changes(raw, g.prefix)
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

// Diff is dir's changes against its last commit (inside dir only, paths
// relative to it), cut at results.MaxDiff. Untracked files aren't in it
// (the summary lists them), nor are submodules, nor files that may hold a
// secret (left out by path, and any section that still names one is
// replaced by a line saying so).
func (r Reader) Diff(ctx context.Context, dir string) (results.Diff, error) {
	root, err := folder(dir)
	if err != nil {
		return results.Diff{}, err
	}
	if err := r.notTooWide(root); err != nil {
		return results.Diff{}, err
	}
	g, ok, err := r.safe(ctx, root)
	if !ok {
		return results.Diff{}, port.ErrNoRepo
	}
	if err != nil {
		return results.Diff{}, err
	}
	defer g.close()
	base := g.head
	if base == "" {
		base = g.empty // no commit yet: against the empty tree
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=all", "--relative", base, "--", "."}
	out, cut, err := g.run(ctx, results.MaxDiff, append(args, results.SecretGlobs()...)...)
	if err != nil {
		return results.Diff{}, err
	}
	if !safeHeaders(string(out)) {
		return results.Diff{}, port.ErrUnsafeRepo
	}
	return results.Diff{Text: hideSecrets(string(out)), Cut: cut}, nil
}

// safeHeaders: no file header of the diff names a path with a "..", "."
// or .git part (the index was checked already; a tree from HEAD wasn't).
func safeHeaders(d string) bool {
	for _, l := range strings.Split(d, "\n") {
		var names string
		switch {
		case strings.HasPrefix(l, "diff --git "):
			names = l[len("diff --git "):]
		case strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "):
			names = l[4:]
		case strings.HasPrefix(l, "rename from "), strings.HasPrefix(l, "rename to "), strings.HasPrefix(l, "copy from "), strings.HasPrefix(l, "copy to "):
			_, names, _ = strings.Cut(l[2:], " ")
			_, names, _ = strings.Cut(names, " ")
		default:
			continue
		}
		for _, w := range strings.Fields(strings.ReplaceAll(names, "\"", " ")) {
			for _, part := range strings.Split(w, "/") {
				if part == ".." || part == "." || dotGit(part) {
					return false
				}
			}
		}
	}
	return true
}

// hideSecrets replaces each section of a diff whose header names a file
// that may hold a secret (on either side, however its name splits) with a
// line saying so.
func hideSecrets(d string) string {
	if d == "" {
		return d
	}
	var b strings.Builder
	lines := strings.SplitAfter(d, "\n")
	hiding := false
	for _, l := range lines {
		if strings.HasPrefix(l, "diff --git ") {
			hiding = secretHeader(strings.TrimSuffix(strings.TrimPrefix(l, "diff --git "), "\n"))
			if hiding {
				b.WriteString(l)
				b.WriteString("not shown: may hold a secret\n")
				continue
			}
		}
		if !hiding {
			b.WriteString(l)
		}
	}
	return b.String()
}

// secretHeader: "a/<old> b/<new>" names a secret, for any split of it at
// " b/" (a name may hold one), quoted or not.
func secretHeader(h string) bool {
	h = strings.ReplaceAll(h, "\"", "")
	if results.Secret(strings.TrimPrefix(h, "a/")) {
		return true
	}
	for i := 0; ; {
		k := strings.Index(h[i:], " b/")
		if k < 0 {
			return false
		}
		k += i
		if results.Secret(strings.TrimPrefix(h[:k], "a/")) || results.Secret(h[k+3:]) {
			return true
		}
		i = k + 1
	}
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
	if err := r.notTooWide(root); err != nil {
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
	// The names as they are on disk: a folder that doesn't tell case
	// apart opens .GIT/config as .git/config.
	real, err := onDisk(root, inside)
	if err != nil {
		return results.File{}, ErrNotFile
	}
	if results.Secret(filepath.ToSlash(inside)) || results.Secret(real) {
		return results.File{}, results.ErrSecret // a link to one inside it
	}
	// Opened through os.Root, which follows no link out of the folder, with
	// no link followed at the end and without waiting on a pipe; checked
	// again once it is open.
	fr, err := os.OpenRoot(root)
	if err != nil {
		return results.File{}, ErrNoFolder
	}
	defer fr.Close()
	f, err := fr.OpenFile(inside, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return results.File{}, ErrNotFile
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return results.File{}, ErrNotFile
	}
	if again, err := onDisk(root, inside); err != nil || results.Secret(again) {
		return results.File{}, results.ErrSecret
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

// onDisk is rel (inside root, no links) with each part named as the
// folder holding it names it, slash-separated.
func onDisk(root, rel string) (string, error) {
	dir := root
	var out []string
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		name := ""
		for _, e := range entries {
			if e.Name() == part {
				name = part
				break
			}
			if name == "" && strings.EqualFold(e.Name(), part) {
				name = e.Name()
			}
		}
		if name == "" {
			name = part
		}
		out = append(out, name)
		dir = filepath.Join(dir, name)
	}
	return strings.Join(out, "/"), nil
}
