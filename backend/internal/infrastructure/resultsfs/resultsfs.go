// Package resultsfs reads an agent's results on the machine that runs it:
// its folder's git state, the diff against the last commit, and one file
// from the folder. Nothing outside the folder is read: a path is checked
// (results.CleanPath), and a link that leads out of the folder, or to a
// file that may hold a secret, is refused once it is resolved.
//
// git runs on a private git folder of this program's (safegit): a config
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
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/safegit"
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

// The checks resultsfs makes itself, from safegit.
var (
	safePath     = safegit.SafePath
	inside       = safegit.Inside
	gitVersionOK = safegit.VersionOK
)

// safe readies safegit's private git folder for root (ok false: not in a
// repository), with its refusals as ports/out/results words them.
func (r Reader) safe(ctx context.Context, root string) (*safegit.Git, bool, error) {
	g, ok, err := safegit.Runner{Git: r.Git, Timeout: r.Timeout}.Open(ctx, root)
	switch {
	case errors.Is(err, safegit.ErrUnsafe):
		err = port.ErrUnsafeRepo
	case errors.Is(err, safegit.ErrPathOutside):
		err = port.ErrPathOutside
	}
	return g, ok, err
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
	defer g.Close()
	s.Branch = g.Branch
	if g.Head != "" {
		if h, _, err := g.Run(ctx, 128, "rev-parse", "--short", g.Head); err == nil {
			s.Head = strings.TrimSpace(string(h))
		}
	}
	raw, _, err := g.Run(ctx, 4<<20, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=all", "--", ".")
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
			return s, port.ErrPathOutside
		}
		if e[0] == 'R' || e[0] == 'C' {
			if i++; i < len(parts) && !safePath(parts[i]) { // the old name
				return s, port.ErrPathOutside
			}
		}
	}
	s.Changed, s.More = changes(raw, g.Prefix)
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
	defer g.Close()
	base := g.Head
	if base == "" {
		base = g.Empty // no commit yet: against the empty tree
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=all", "--relative", base, "--", "."}
	out, cut, err := g.Run(ctx, results.MaxDiff, append(args, results.SecretGlobs()...)...)
	if err != nil {
		return results.Diff{}, err
	}
	if !safeHeaders(string(out)) {
		return results.Diff{}, port.ErrPathOutside
	}
	return results.Diff{Text: hideSecrets(string(out)), Cut: cut}, nil
}

// safeHeaders: no file header of the diff names a path with a "..", "."
// or .git part (the index was checked already; a tree from HEAD wasn't).
// Only headers are read: after each "diff --git" line, the lines up to the
// first hunk ("@@") or "Binary files"; the content after that may hold
// anything ("-- a comment" removed reads "--- a comment"), and is skipped
// until the next "diff --git".
func safeHeaders(d string) bool {
	inHeader := false
	for _, l := range strings.Split(d, "\n") {
		if strings.HasPrefix(l, "diff --git ") {
			inHeader = true
			if !safeGitLine(l[len("diff --git "):]) {
				return false
			}
			continue
		}
		if !inHeader {
			continue
		}
		var name string
		var prefixed bool
		switch {
		case strings.HasPrefix(l, "@@"), strings.HasPrefix(l, "Binary files "):
			inHeader = false
			continue
		case strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "+++ "):
			name, prefixed = l[4:], true
		case strings.HasPrefix(l, "rename from "), strings.HasPrefix(l, "copy from "):
			name = l[strings.Index(l, " from ")+len(" from "):]
		case strings.HasPrefix(l, "rename to "), strings.HasPrefix(l, "copy to "):
			name = l[strings.Index(l, " to ")+len(" to "):]
		default:
			continue // index, mode, similarity lines
		}
		p, ok := headerName(name, prefixed)
		if !ok || (p != "" && !safePath(p)) {
			return false
		}
	}
	return true
}

// headerName is the path a header names, as git writes it with
// core.quotePath false (the private config): C-quoted when it holds a
// control character, a quote or a backslash, else bare, followed by a tab
// when it holds a space ("---" and "+++" lines). prefixed: an "a/" or
// "b/" comes first, or the name is /dev/null (""). false: not a name git
// writes.
func headerName(s string, prefixed bool) (string, bool) {
	if prefixed {
		s, _, _ = strings.Cut(s, "\t")
	}
	if strings.HasPrefix(s, `"`) {
		u, ok := cUnquote(s)
		if !ok {
			return "", false
		}
		s = u
	}
	if !prefixed {
		return s, true
	}
	if s == "/dev/null" {
		return "", true
	}
	if rest, ok := strings.CutPrefix(s, "a/"); ok {
		return rest, true
	}
	if rest, ok := strings.CutPrefix(s, "b/"); ok {
		return rest, true
	}
	return "", false
}

// cUnquote reads a C-quoted name as git writes it (octal escapes for
// bytes, \t \n \" \\ and the like), where Go's Unquote would refuse it.
func cUnquote(s string) (string, bool) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", false
	}
	s = s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i++; i >= len(s) {
			return "", false
		}
		switch c = s[i]; c {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '"', '\\':
			b.WriteByte(c)
		default:
			if c < '0' || c > '3' || i+3 > len(s) {
				return "", false
			}
			n, err := strconv.ParseUint(s[i:i+3], 8, 8)
			if err != nil {
				return "", false
			}
			b.WriteByte(byte(n))
			i += 2
		}
	}
	return b.String(), true
}

// safeGitLine checks a "diff --git" line's two names: both quoted, or both
// bare and the same (a change without a rename: "a/x b/x"). Bare names
// that differ are a rename or copy, whose "rename from/to" lines name
// them; with no such lines, "---" and "+++" do. A line that splits no
// way is refused.
func safeGitLine(h string) bool {
	if strings.HasPrefix(h, `"`) {
		// Quoted first name: find its end, then the second name.
		end := -1
		for i := 1; i < len(h); i++ {
			if h[i] == '\\' {
				i++
				continue
			}
			if h[i] == '"' {
				end = i
				break
			}
		}
		if end < 0 || end+1 >= len(h) || h[end+1] != ' ' {
			return false
		}
		a, ok := headerName(h[:end+1], true)
		if !ok || (a != "" && !safePath(a)) {
			return false
		}
		bn, ok := headerName(h[end+2:], true)
		return ok && (bn == "" || safePath(bn))
	}
	if strings.HasSuffix(h, `"`) {
		i := strings.LastIndex(h[:len(h)-1], ` "`)
		for i >= 0 {
			if a, ok := headerName(h[:i], true); ok {
				bn, ok := headerName(h[i+1:], true)
				return ok && (a == "" || safePath(a)) && (bn == "" || safePath(bn))
			}
			i = strings.LastIndex(h[:i], ` "`)
		}
		return false
	}
	// Both bare: the same name twice, "a/<n> b/<n>".
	if len(h)%2 == 1 {
		half := (len(h) - 1) / 2
		if h[half] == ' ' && strings.HasPrefix(h, "a/") && strings.HasPrefix(h[half+1:], "b/") && h[2:half] == h[half+3:] {
			return safePath(h[2:half])
		}
	}
	return true // a rename or copy with bare names: its own lines are checked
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
	f, err := fr.OpenFile(inside, os.O_RDONLY|safegit.OpenFlags, 0)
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
