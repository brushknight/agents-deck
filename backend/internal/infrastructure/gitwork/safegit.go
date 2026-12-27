package gitwork

// Copied from resultsfs (the results reader) on the results branch, with
// only what State needs: both should become one package once both have
// landed.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// safeGit runs git on a repository with none of the repository's own git
// files in play: each read gets a private git folder in this program's
// temp space with
//   - a config written here, holding only allowedConfig's keys copied from
//     the repository's (read once, as plain values), so no filter, diff
//     driver, hook, helper, remote or include of the repository's exists;
//   - no hooks and no info/attributes; info/exclude copied (patterns only);
//   - objects/info/alternates naming the repository's objects folder,
//     checked to be inside the repository's own folder, so objects are
//     only read;
//   - HEAD as the commit id the repository's HEAD named when it was read;
//   - a copy of the index.
//
// git runs with that folder as GIT_DIR and the repository's folder as the
// work tree, no system or global config, an empty HOME, no lazy fetch, no
// protocol allowed, attributes from the empty tree (so the folder's
// .gitattributes picks nothing), and the fixed overrides below on top. The
// repository can change its own .git while it is read: git never looks at
// it. git 2.44 or later is needed (--no-lazy-fetch); an older one isn't
// run (ErrUnsafeRepo). The folder is removed after the read.
type safeGit struct {
	r       reader
	dir     string // where git runs: the agent's folder
	tmp     string // the private folder, removed by close
	head    string // the commit id HEAD named, "" with no commit yet
	branch  string // HEAD's branch, "" when detached
	prefix  string // dir inside the work tree, with a trailing slash ("" at its top)
	empty   string // the empty tree's id in this repository's hash
	rd      repoDirs
	format  string
	env     []string
	globals []string
}

// errUnsafe: the repository's git folder can't be read as it is meant to,
// or git is older than 2.44.
var errUnsafe = errors.New("this folder's git repository can't be read safely here (git 2.44 or later is needed, and a git folder of the usual shape)")

// reader runs git (on PATH) with a time limit.
type reader struct{ Timeout time.Duration }

func (reader) git() string { return "git" }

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

// fixedConfig is set on every run on top of the private config, as a
// second guard.
var fixedConfig = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
	{"core.attributesFile", os.DevNull},
	{"core.excludesFile", os.DevNull},
	{"core.quotePath", "false"},
	{"core.pager", "cat"},
	{"core.sshCommand", ""},
	{"core.askPass", ""},
	{"diff.external", ""},
	{"color.ui", "false"},
	{"submodule.recurse", "false"},
	{"status.submoduleSummary", "false"},
	{"diff.ignoreSubmodules", "all"},
	{"credential.helper", ""},
	{"protocol.allow", "never"},
	{"fetch.recurseSubmodules", "false"},
}

// allowedConfig: the keys copied from the repository's config, and the
// values each may have (nil: a boolean). Nothing else is copied. They are
// what status and diff need to read the folder as the repository does.
var allowedConfig = map[string][]string{
	"core.repositoryformatversion": {"0", "1"},
	"extensions.objectformat":      {"sha1", "sha256"},
	"core.filemode":                nil,
	"core.symlinks":                nil,
	"core.ignorecase":              nil,
	"core.precomposeunicode":       nil,
	"core.autocrlf":                {"true", "false", "input"},
	"core.eol":                     {"lf", "crlf", "native"},
}

// Caps on what is copied from the repository's git folder.
const (
	maxConfig = 1 << 20
	maxSmall  = 64 << 10  // HEAD, a ref, info/exclude
	maxPacked = 32 << 20  // packed-refs
	maxIndex  = 256 << 20 // the index
)

// gitVersionOK: git is 2.44 or later (--no-lazy-fetch, --attr-source).
func gitVersionOK(out string) bool {
	f := strings.Fields(out) // "git version 2.54.0 (Apple Git-157)"
	if len(f) < 3 {
		return false
	}
	v := strings.SplitN(f[2], ".", 3)
	if len(v) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(v[0])
	minor, err2 := strconv.Atoi(v[1])
	return err1 == nil && err2 == nil && (major > 2 || major == 2 && minor >= 44)
}

// repoOf finds the repository root is in without running git: the work
// tree's top (the nearest folder up with a .git), its git folder and its
// common git folder (they differ for a linked worktree). ok false: root
// isn't in a repository.
type repoDirs struct{ top, gitDir, common string }

func repoOf(root string) (repoDirs, bool, error) {
	for d := root; ; d = filepath.Dir(d) {
		dot := filepath.Join(d, ".git")
		st, err := os.Lstat(dot)
		if err == nil {
			rd := repoDirs{top: d}
			switch {
			case st.IsDir():
				rd.gitDir = dot
			case st.Mode().IsRegular():
				// "gitdir: <path>": a linked worktree or a submodule.
				b, err := readFile(d, ".git", maxSmall)
				if err != nil {
					return rd, true, errUnsafe
				}
				p, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
				if !ok || p == "" {
					return rd, true, errUnsafe
				}
				if !filepath.IsAbs(p) {
					p = filepath.Join(d, p)
				}
				rd.gitDir = p
			default:
				return rd, true, errUnsafe
			}
			if rd.gitDir, err = realDir(rd.gitDir); err != nil {
				return rd, true, errUnsafe
			}
			rd.common = rd.gitDir
			if b, err := readFile(rd.gitDir, "commondir", maxSmall); err == nil {
				p := strings.TrimSpace(string(b))
				if !filepath.IsAbs(p) {
					p = filepath.Join(rd.gitDir, p)
				}
				if rd.common, err = realDir(p); err != nil {
					return rd, true, errUnsafe
				}
			}
			return rd, true, nil
		}
		if filepath.Dir(d) == d {
			return repoDirs{}, false, nil
		}
	}
}

func realDir(p string) (string, error) {
	p, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(p); err != nil || !st.IsDir() {
		return "", errors.New("not a folder")
	}
	return p, nil
}

// inside: p is base or below it.
func inside(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// owner is the folder whose repository the common git folder is: the
// parent of the nearest folder up named .git (a submodule's git folder is
// in its superproject's .git/modules).
func owner(common string) string {
	for d := common; filepath.Dir(d) != d; d = filepath.Dir(d) {
		if filepath.Base(d) == ".git" {
			return filepath.Dir(d)
		}
	}
	return ""
}

// readFile reads rel in dir: a regular file, no link followed (os.Root
// and O_NOFOLLOW), at most max bytes (errTooLarge when over).
var errTooLarge = errors.New("too large")

func readFile(dir, rel string, max int64) ([]byte, error) {
	b, _, err := readFileTime(dir, rel, max)
	return b, err
}

// readFileTime is readFile with the file's modification time.
func readFileTime(dir, rel string, max int64) ([]byte, time.Time, error) {
	fr, err := os.OpenRoot(dir)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer fr.Close()
	f, err := fr.OpenFile(rel, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, time.Time{}, errors.New("not a file")
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if int64(len(b)) > max {
		return nil, time.Time{}, errTooLarge
	}
	return b, st.ModTime(), nil
}

// copyConfig is the private config: allowedConfig's keys whose values the
// repository's config (read once, then parsed by git as a plain file of
// this program's, without includes) has and allows, and core.bare false.
func (r reader) copyConfig(ctx context.Context, rd repoDirs, tmp string) (string, error) {
	b, err := readFile(rd.common, "config", maxConfig)
	if err != nil {
		return "", errUnsafe
	}
	snap := filepath.Join(tmp, "repo-config")
	if err := os.WriteFile(snap, b, 0o600); err != nil {
		return "", err
	}
	env := append(r.bareEnv(tmp), "GIT_CEILING_DIRECTORIES="+filepath.Dir(tmp))
	list, err := r.exec(ctx, tmp, env, maxConfig, "config", "--file", snap, "--no-includes", "--list", "-z")
	if err != nil {
		return "", errUnsafe
	}
	got := map[string]string{}
	for _, e := range strings.Split(string(list), "\x00") {
		key, val, _ := strings.Cut(e, "\n")
		key = strings.ToLower(key)
		allowed, ok := allowedConfig[key]
		if !ok {
			continue
		}
		val = strings.ToLower(strings.TrimSpace(val))
		if allowed == nil {
			switch val {
			case "true", "yes", "on", "1":
				val = "true"
			case "false", "no", "off", "0", "":
				val = "false"
			default:
				continue
			}
		} else if !oneOf(val, allowed) {
			continue
		}
		got[key] = val // the last one wins, as in git
	}
	var c strings.Builder
	c.WriteString("[core]\n\tbare = false\n")
	for _, k := range []string{"core.repositoryformatversion", "core.filemode", "core.symlinks", "core.ignorecase", "core.precomposeunicode", "core.autocrlf", "core.eol"} {
		if v, ok := got[k]; ok {
			fmt.Fprintf(&c, "\t%s = %s\n", strings.TrimPrefix(k, "core."), v)
		}
	}
	if v, ok := got["extensions.objectformat"]; ok {
		if got["core.repositoryformatversion"] != "1" {
			return "", errUnsafe
		}
		fmt.Fprintf(&c, "[extensions]\n\tobjectformat = %s\n", v)
	}
	return got["extensions.objectformat"], os.WriteFile(filepath.Join(tmp, "git", "config"), []byte(c.String()), 0o600)
}

func oneOf(v string, l []string) bool {
	for _, x := range l {
		if v == x {
			return true
		}
	}
	return false
}

// isHash: a full object id in the repository's hash.
func isHash(s, format string) bool {
	n := 40
	if format == "sha256" {
		n = 64
	}
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// resolveHead reads HEAD once: the commit id it names (through one branch,
// loose or packed) and the branch. A branch with no commit gives no id.
func resolveHead(rd repoDirs, format string) (id, branch string, err error) {
	b, err := readFile(rd.gitDir, "HEAD", maxSmall)
	if err != nil {
		return "", "", errUnsafe
	}
	h := strings.TrimSpace(string(b))
	ref, sym := strings.CutPrefix(h, "ref: ")
	if !sym {
		if !isHash(h, format) {
			return "", "", errUnsafe
		}
		return h, "", nil
	}
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(ref, "refs/") || strings.Contains(ref, "..") || strings.ContainsAny(ref, "\\\x00") {
		return "", "", errUnsafe
	}
	branch = strings.TrimPrefix(ref, "refs/heads/")
	if b, err := readFile(rd.common, filepath.FromSlash(ref), maxSmall); err == nil {
		id = strings.TrimSpace(string(b))
		if !isHash(id, format) {
			return "", "", errUnsafe // a ref naming a ref, or not an id
		}
		return id, branch, nil
	}
	if b, err := readFile(rd.common, "packed-refs", maxPacked); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			hash, name, ok := strings.Cut(strings.TrimSpace(l), " ")
			if ok && name == ref {
				if !isHash(hash, format) {
					return "", "", errUnsafe
				}
				return hash, branch, nil
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", errUnsafe
	}
	return "", branch, nil // a branch with no commit yet
}

// safe readies a private git folder for root (resolved), or ok false when
// root isn't in a repository. ErrUnsafeRepo when git is too old or the
// repository's git folder can't be read as it is meant to.
func (r reader) safe(ctx context.Context, root string) (g *safeGit, ok bool, err error) {
	rd, ok, err := repoOf(root)
	if !ok || err != nil {
		return nil, ok, err
	}
	v, err := r.exec(ctx, "", nil, 256, "version")
	if err != nil || !gitVersionOK(string(v)) {
		return nil, true, errUnsafe
	}
	// The objects are read where they are, from inside the repository's
	// own folder only, and without alternates of the repository's.
	objects, err := realDir(filepath.Join(rd.common, "objects"))
	if err != nil {
		return nil, true, errUnsafe
	}
	own := owner(rd.common)
	if own == "" || !inside(own, objects) {
		return nil, true, errUnsafe
	}
	if _, err := os.Lstat(filepath.Join(objects, "info", "alternates")); !errors.Is(err, os.ErrNotExist) {
		return nil, true, errUnsafe
	}
	tmp, err := os.MkdirTemp("", "agents-deck-git-")
	if err != nil {
		return nil, true, err
	}
	g = &safeGit{r: r, dir: root, tmp: tmp}
	defer func() {
		if err != nil {
			g.close()
			g = nil
		}
	}()
	gd := filepath.Join(tmp, "git")
	for _, d := range []string{filepath.Join(gd, "objects", "info"), filepath.Join(gd, "refs"), filepath.Join(gd, "info"), filepath.Join(tmp, "home")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return g, true, err
		}
	}
	format, err := r.copyConfig(ctx, rd, tmp)
	if err != nil {
		return g, true, err
	}
	g.rd, g.format = rd, format
	if err := os.WriteFile(filepath.Join(gd, "objects", "info", "alternates"), []byte(objects+"\n"), 0o600); err != nil {
		return g, true, err
	}
	if g.head, g.branch, err = resolveHead(rd, format); err != nil {
		return g, true, err
	}
	head := "ref: refs/heads/none\n" // no commit yet
	if g.head != "" {
		head = g.head + "\n"
	}
	if err := os.WriteFile(filepath.Join(gd, "HEAD"), []byte(head), 0o600); err != nil {
		return g, true, err
	}
	if b, err := readFile(rd.common, filepath.Join("info", "exclude"), maxSmall); err == nil {
		_ = os.WriteFile(filepath.Join(gd, "info", "exclude"), b, 0o600)
	}
	index := filepath.Join(tmp, "index")
	switch b, mod, err := readFileTime(rd.gitDir, "index", maxIndex); {
	case err == nil:
		// The copy keeps the index's time: git takes a file changed in
		// the same moment as the index as maybe changed (racy git), and a
		// newer index would hide such a change.
		if err := os.WriteFile(index, b, 0o600); err != nil {
			return g, true, err
		}
		if err := os.Chtimes(index, mod, mod); err != nil {
			return g, true, err
		}
	case errors.Is(err, errTooLarge):
		return g, true, errUnsafe
	case !errors.Is(err, os.ErrNotExist):
		return g, true, errUnsafe
	}
	g.prefix, _ = filepath.Rel(rd.top, root)
	if g.prefix = filepath.ToSlash(g.prefix); g.prefix == "." {
		g.prefix = ""
	} else {
		g.prefix += "/"
	}
	g.env = append(r.bareEnv(tmp), "GIT_DIR="+gd, "GIT_WORK_TREE="+rd.top, "GIT_INDEX_FILE="+index)
	g.env = append(g.env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(fixedConfig)))
	for i, p := range fixedConfig {
		g.env = append(g.env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, p[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, p[1]))
	}
	empty, err := r.exec(ctx, "", g.env, 256, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return g, true, errUnsafe
	}
	g.empty = strings.TrimSpace(string(empty))
	if !isHash(g.empty, format) {
		return g, true, errUnsafe
	}
	g.globals = []string{"--no-lazy-fetch", "--no-replace-objects", "-c", "protocol.allow=never", "--attr-source=" + g.empty}
	if err := checkIndex(func(max int, args ...string) ([]byte, bool, error) { return g.run(ctx, max, args...) }); err != nil {
		return g, true, err
	}
	return g, true, nil
}

// errPathOutside: an entry of the repository's index would have git read
// or write a file outside the work tree, or in its .git folder.
var errPathOutside = errors.New("this folder's git index has an entry outside the folder or in its .git folder: not read")

// checkIndex lists the index (run: git with the checked repository) and
// wants every path in it to stay in the work tree: an entry such as
// web/../../outside.txt would have git read, or write, a file outside it.
// The same check as resultsfs's.
func checkIndex(run func(max int, args ...string) ([]byte, bool, error)) error {
	staged, cut, err := run(maxIndex, "ls-files", "-z", "--stage")
	if err != nil || cut {
		return errUnsafe
	}
	for _, e := range strings.Split(string(staged), "\x00") {
		if e == "" {
			continue
		}
		_, name, ok := strings.Cut(e, "\t")
		if !ok {
			return errUnsafe
		}
		if !safePath(name) {
			return errPathOutside
		}
	}
	return nil
}

// safePath: a path git may read in the work tree, as git's own
// verify_path has it: relative, no empty, "." or ".." part, no .git part
// (in any case, nor its NTFS short name or HFS lookalikes), no backslash.
func safePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") || len(p) > 1 && p[1] == ':' {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || dotGit(part) {
			return false
		}
	}
	return true
}

// dotGit: part names the .git folder on some file system: ".git" in any
// case, with trailing dots or spaces (NTFS), its short name "git~1", or
// with characters HFS+ ignores (zero-width ones) in it.
func dotGit(part string) bool {
	var b strings.Builder
	for _, r := range part {
		switch r {
		case '\u200c', '\u200d', '\u200e', '\u200f', '\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
			'\u206a', '\u206b', '\u206c', '\u206d', '\u206e', '\u206f', '\ufeff':
			continue // HFS+ ignores these
		}
		b.WriteRune(r)
	}
	n := strings.ToLower(strings.TrimRight(b.String(), ". "))
	return n == ".git" || n == "git~1"
}

// bareEnv: no system or global config, an empty HOME, no prompts, no lazy
// fetch, no optional locks.
func (r reader) bareEnv(tmp string) []string {
	home := filepath.Join(tmp, "home")
	return []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=" + home, "XDG_CONFIG_HOME=" + home,
		"GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1"}
}

func (g *safeGit) close() { _ = os.RemoveAll(g.tmp) }

// run runs git in the agent's folder on the private git folder.
func (g *safeGit) run(ctx context.Context, max int, args ...string) ([]byte, bool, error) {
	return g.r.execCut(ctx, g.dir, g.env, max, append(append([]string{}, g.globals...), args...)...)
}

func (r reader) exec(ctx context.Context, dir string, env []string, max int, args ...string) ([]byte, error) {
	out, _, err := r.execCut(ctx, dir, env, max, args...)
	return out, err
}

// baseEnv is this program's environment without any GIT_ variable (a
// GIT_DIR, GIT_CONFIG_PARAMETERS or GIT_OBJECT_DIRECTORY of the daemon's
// own would change what git reads).
func baseEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "GIT_") {
			out = append(out, e)
		}
	}
	return out
}

// execCut runs git (in dir, unless "") and gives at most max bytes of its
// output (cut true when there was more).
func (r reader) execCut(ctx context.Context, dir string, env []string, max int, args ...string) (out []byte, cut bool, err error) {
	t := r.Timeout
	if t == 0 {
		t = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.git(), args...)
	cmd.Dir = dir
	cmd.Env = append(baseEnv(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_CONFIG_COUNT=0", "GIT_EXTERNAL_DIFF=", "GIT_PAGER=cat")
	cmd.Env = append(cmd.Env, env...)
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
		name := ""
		for _, a := range args {
			if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") {
				name = a
				break
			}
		}
		return out, cut, fmt.Errorf("git %s: %v: %s", name, err, strings.TrimSpace(errb.String()))
	}
	return out, cut, nil
}
