// Package gitwork is how an agent's work moves between machines: through
// git (domain/handover). The machine an agent leaves says which branch and
// commit its folder is on and whether everything is pushed; the machine
// it moves to fetches and fast-forwards its own folder to that commit,
// when it can do so without touching changes of its own.
//
// Neither side lets the folder's own git configuration run a program.
// State only reads, through a private git folder (package safegit): none of
// the repository's config, hooks or attributes is in play. Sync has to
// write the real repository, so it reads the repository's config once
// first and refuses one that names a program (filters, drivers, helpers,
// hooks, includes, URL rewrites), runs git with no system or global
// config, an empty HOME and fixed overrides, and fetches only from the
// origin URL it read, over https or ssh.
package gitwork

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/safegit"
)

// The refusals of safegit, as gitwork returns them.
var (
	errUnsafe      = safegit.ErrUnsafe
	errPathOutside = safegit.ErrPathOutside
)

const quick = 20 * time.Second

// State is where the work in folder stands: its branch and commit, the
// upstream, and what isn't pushed yet. A folder that isn't in a git
// repository gives an empty Work and no error.
func State(ctx context.Context, folder string) (handover.Work, error) {
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return handover.Work{}, err
	}
	r := safegit.Runner{Timeout: quick}
	g, ok, err := r.Open(ctx, root)
	if !ok {
		return handover.Work{}, nil
	}
	if err != nil {
		return handover.Work{}, err
	}
	defer g.Close()
	if g.Head == "" {
		return handover.Work{Unpushed: "the repository has no commit yet"}, nil
	}
	w := handover.Work{Commit: g.Head, Branch: g.Branch}
	status, _, err := g.Run(ctx, 1<<20, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return w, err
	}
	var why []string
	if s := strings.TrimSpace(string(status)); s != "" {
		why = append(why, fmt.Sprintf("%d changed files not committed", len(strings.Split(s, "\n"))))
	}
	if w.Branch == "" {
		why = append(why, "not on a branch")
	} else if up, id := upstream(ctx, g, w.Branch); up == "" {
		why = append(why, "branch "+w.Branch+" has no upstream")
	} else {
		w.Upstream = up
		if id == "" {
			why = append(why, "branch "+w.Branch+" isn't on "+up+" yet")
		} else if n, _, err := g.Run(ctx, 64, "rev-list", "--count", id+".."+g.Head); err == nil && strings.TrimSpace(string(n)) != "0" {
			why = append(why, strings.TrimSpace(string(n))+" commits not pushed to "+up)
		}
	}
	w.Unpushed = strings.Join(why, ", ")
	return w, nil
}

// upstream is branch's upstream as the repository's config names it
// (branch.<b>.remote and .merge, read from the snapshot as plain values),
// "origin/main", and the commit that remote-tracking branch is at ("" when
// it has none).
func upstream(ctx context.Context, g *safegit.Git, branch string) (name, id string) {
	get := func(key string) string {
		out, err := g.R.Exec(ctx, g.Tmp, append(g.R.BareEnv(g.Tmp), "GIT_CEILING_DIRECTORIES="+filepath.Dir(g.Tmp)), 4096,
			"config", "--file", filepath.Join(g.Tmp, "repo-config"), "--no-includes", "--get", key)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	remote, merge := get("branch."+branch+".remote"), get("branch."+branch+".merge")
	short, ok := strings.CutPrefix(merge, "refs/heads/")
	if remote == "" || remote == "." || !ok || !safeName(remote) || !safeName(short) {
		return "", ""
	}
	name = remote + "/" + short
	id, _ = readRef(g.Repo, "refs/remotes/"+name, g.Format)
	return name, id
}

// safeName: a remote or branch name with nothing odd in it.
func safeName(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && !strings.Contains(s, "..") && !strings.ContainsAny(s, " \\\x00:~^?*[\x7f") &&
		!strings.HasSuffix(s, ".lock") && !strings.HasSuffix(s, "/") && !strings.HasPrefix(s, "/")
}

// readRef is the commit id ref names, loose or packed ("" when there is
// no such ref).
func readRef(rd safegit.Repo, ref, format string) (string, error) {
	if b, err := safegit.ReadFile(rd.Common, filepath.FromSlash(ref), safegit.MaxSmall); err == nil {
		id := strings.TrimSpace(string(b))
		if !safegit.IsHash(id, format) {
			return "", errUnsafe
		}
		return id, nil
	}
	b, err := safegit.ReadFile(rd.Common, "packed-refs", safegit.MaxPacked)
	if err != nil {
		return "", nil
	}
	for _, l := range strings.Split(string(b), "\n") {
		hash, name, ok := strings.Cut(strings.TrimSpace(l), " ")
		if ok && name == ref && safegit.IsHash(hash, format) {
			return hash, nil
		}
	}
	return "", nil
}

// programKeys are config keys (lower case; "*" one part) that make git
// run a program, or read more config; a repository whose own config has
// any of them isn't synced. A key ending in "." is a prefix.
var programKeys = []string{
	"filter.", "include.", "includeif.", "credential.", "protocol.", "core.sshcommand", "core.gitproxy",
	"core.fsmonitor", "core.hookspath", "core.askpass", "core.editor", "core.pager", "core.alternaterefscommand",
	"diff.external", "diff.*.command", "diff.*.textconv", "merge.*.driver", "remote.*.uploadpack",
	"remote.*.receivepack", "remote.*.vcs", "remote.*.proxy", "url.*.insteadof", "url.*.pushinsteadof",
	"gpg.program", "gpg.*.program", "sequence.editor", "uploadpack.packobjectshook", "http.proxy", "submodule.",
}

// programKey: key (lower case) is one of programKeys.
func programKey(key string) bool {
	parts := strings.Split(key, ".")
	for _, p := range programKeys {
		if strings.HasSuffix(p, ".") {
			if strings.HasPrefix(key, p) {
				return true
			}
			continue
		}
		want := strings.Split(p, ".")
		if len(parts) < len(want) {
			continue
		}
		// The first part and the last match; a "*" stands for the middle
		// (a subsection may hold dots).
		if want[0] != parts[0] || want[len(want)-1] != parts[len(parts)-1] {
			continue
		}
		if len(want) == 2 && len(parts) == 2 || len(want) == 3 && len(parts) >= 3 {
			return true
		}
	}
	return false
}

// syncer runs git on the real repository of the folder it syncs.
type syncer struct {
	r   safegit.Runner
	dir string
	tmp string // an empty HOME
	env []string
	// treeEnv runs git on a git folder of the sync's own (gd), with the
	// repository's objects and index: every run that reads or writes the
	// folder's files. Its config is the checked one and it has no
	// info/attributes, so nothing in the repository's git folder, even
	// changed and changed back within one run, names a program for those.
	treeEnv []string
	gd      string
	url     string // origin's URL, read once
	common  string
	rd      safegit.Repo
	empty   string // the empty tree's id: every run's --attr-source
	// seen is what the checked files held (nil: absent): config,
	// config.worktree, info/attributes. Each git run is checked against
	// it before and after; changed is set at the first difference.
	seen    map[string][]byte
	busy    bool        // an agent of this deck got into the repository: git stopped
	dot     os.FileInfo // <top>/.git as checked: a folder must stay the same folder
	changed bool
	partly  bool // a failed move couldn't be put back (putBack)
	wrote   bool // a read-tree ran git (it may have written files)
	locked  bool // the put-back found index.lock left in the git folder
}

// errChanged: the repository's config or attributes changed after they
// were checked.
var errChanged = errors.New("the repository's config changed while the folder was being synced")

// errBusy: an agent of this deck started in the repository during the sync.
var errBusy = errors.New("an agent here started working in the repository")

// watched are the files whose change stops a sync.
func watched(rd safegit.Repo, gd string) [][2]string {
	if gd != "" { // the sync's own git folder too
		return append(watched(rd, ""), [2]string{gd, "config"}, [2]string{gd, filepath.Join("info", "attributes")})
	}
	return [][2]string{{rd.Common, "config"}, {rd.GitDir, "config.worktree"}, {rd.GitDir, "commondir"}, {rd.Top, ".git"}, {rd.GitDir, filepath.Join("info", "attributes")}, {rd.Common, filepath.Join("info", "attributes")}}
}

func snapshot(rd safegit.Repo, gd string) map[string][]byte {
	out := map[string][]byte{}
	for _, f := range watched(rd, gd) {
		if f[1] == ".git" {
			if st, err := os.Lstat(filepath.Join(f[0], f[1])); err == nil && st.IsDir() {
				out[filepath.Join(f[0], f[1])] = []byte("\x00folder") // its identity: syncer.dot
				continue
			}
		}
		b, err := safegit.ReadFile(f[0], f[1], safegit.MaxConfig)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			b = []byte("\x00unreadable: " + err.Error())
		}
		out[filepath.Join(f[0], f[1])] = b
	}
	return out
}

// same: the watched files hold what they held when checked.
func (s *syncer) same() bool {
	if s.changed {
		return false
	}
	now := snapshot(s.rd, s.gd)
	if s.dot != nil {
		st, err := os.Lstat(filepath.Join(s.rd.Top, ".git"))
		if err != nil || !os.SameFile(st, s.dot) {
			s.changed = true
			return false
		}
	}
	for k, v := range s.seen {
		if string(now[k]) != string(v) || (now[k] == nil) != (v == nil) {
			s.changed = true
			return false
		}
	}
	return true
}

// syncFixed is set on every run of Sync, on top of the repository's own
// config (which was checked for program keys).
var syncFixed = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
	{"core.attributesFile", os.DevNull},
	{"core.sshCommand", ""},
	{"core.askPass", ""},
	{"core.pager", "cat"},
	{"credential.helper", ""},
	{"diff.external", ""},
	{"submodule.recurse", "false"},
	{"fetch.recurseSubmodules", "false"},
	{"protocol.allow", "never"},
	{"protocol.https.allow", "always"},
	{"protocol.ssh.allow", "always"},
	{"advice.detachedHead", "false"},
}

// newSyncer checks folder's repository and readies the runs: ok false when
// the folder isn't in a repository; an error says why it isn't synced.
func newSyncer(ctx context.Context, folder string) (*syncer, bool, error) {
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return nil, false, err
	}
	rd, ok, err := safegit.FindRepo(root)
	if !ok {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, errUnsafe
	}
	r := safegit.Runner{Timeout: quick}
	if v, err := r.Exec(ctx, "", nil, 256, "version"); err != nil || !safegit.VersionOK(string(v)) {
		return nil, true, errors.New("git here is older than 2.44")
	}
	for _, d := range []string{rd.GitDir, rd.Common} {
		if _, err := os.Lstat(filepath.Join(d, "info", "attributes")); !errors.Is(err, os.ErrNotExist) {
			return nil, true, errors.New("the repository has a .git/info/attributes file, which can name programs for git to run")
		}
	}
	tmp, err := os.MkdirTemp("", "agents-deck-git-")
	if err != nil {
		return nil, true, err
	}
	s := &syncer{r: r, dir: root, tmp: tmp, common: rd.Common, rd: rd, seen: snapshot(rd, "")}
	if st, err := os.Lstat(filepath.Join(rd.Top, ".git")); err == nil && st.IsDir() {
		s.dot = st
	}
	if err := os.MkdirAll(filepath.Join(tmp, "home"), 0o700); err != nil {
		s.close()
		return nil, true, err
	}
	conf := map[string]string{}
	for _, f := range [][2]string{{rd.Common, "config"}, {rd.GitDir, "config.worktree"}} {
		b, err := safegit.ReadFile(f[0], f[1], safegit.MaxConfig)
		if errors.Is(err, os.ErrNotExist) && f[1] == "config.worktree" {
			continue
		}
		if err != nil {
			s.close()
			return nil, true, errUnsafe
		}
		snap := filepath.Join(tmp, f[1])
		if err := os.WriteFile(snap, b, 0o600); err != nil {
			s.close()
			return nil, true, err
		}
		list, err := r.Exec(ctx, tmp, append(r.BareEnv(tmp), "GIT_CEILING_DIRECTORIES="+filepath.Dir(tmp)), safegit.MaxConfig, "config", "--file", snap, "--no-includes", "--list", "-z")
		if err != nil {
			s.close()
			return nil, true, errUnsafe
		}
		for _, e := range strings.Split(string(list), "\x00") {
			key, val, _ := strings.Cut(e, "\n")
			if key == "" {
				continue
			}
			key = strings.ToLower(key)
			if programKey(key) {
				s.close()
				return nil, true, fmt.Errorf("the repository's config sets %s, which can make git run a program", key)
			}
			conf[key] = val
		}
	}
	s.url = conf["remote.origin.url"]
	if conf["core.sparsecheckout"] == "true" || conf["core.splitindex"] == "true" {
		s.close()
		return nil, true, errors.New("the folder is a sparse checkout or has a split index, which Sync doesn't handle")
	}
	if err := s.privateDir(conf); err != nil {
		s.close()
		return nil, true, err
	}
	for k, v := range snapshot(rd, s.gd) {
		if _, ok := s.seen[k]; !ok { // the sync's own git folder's files
			s.seen[k] = v
		}
	}
	fixed := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(syncFixed))}
	for i, p := range syncFixed {
		fixed = append(fixed, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, p[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, p[1]))
	}
	// The repository as checked, pinned: no run finds it again from the
	// folder, so a .git file or commondir pointed elsewhere later changes
	// nothing git reads (and stops the sync: both are watched).
	s.env = append(append(r.BareEnv(tmp), "GIT_DIR="+rd.GitDir, "GIT_COMMON_DIR="+rd.Common, "GIT_WORK_TREE="+rd.Top), fixed...)
	s.treeEnv = append(append(r.BareEnv(tmp), "GIT_DIR="+s.gd, "GIT_OBJECT_DIRECTORY="+filepath.Join(rd.Common, "objects"),
		"GIT_INDEX_FILE="+filepath.Join(rd.GitDir, "index"), "GIT_WORK_TREE="+rd.Top), fixed...)
	empty, err := r.Exec(ctx, root, s.env, 256, "hash-object", "-t", "tree", os.DevNull)
	if s.empty = strings.TrimSpace(string(empty)); err != nil || !safegit.IsHash(s.empty, "sha1") && !safegit.IsHash(s.empty, "sha256") {
		s.close()
		return nil, true, errUnsafe
	}
	if err := safegit.CheckIndex(func(max int, args ...string) ([]byte, bool, error) {
		return r.ExecCut(ctx, root, s.env, max, args...)
	}); err != nil {
		s.close()
		return nil, true, err
	}
	if !s.same() { // changed while it was read
		s.close()
		return nil, true, errChanged
	}
	return s, true, nil
}

func (s *syncer) close() { _ = os.RemoveAll(s.tmp) }

// treeKeys are the checked config's keys the sync's own git folder takes:
// how files are written out, and the object format. None runs a program.
var treeKeys = []string{"core.repositoryformatversion", "extensions.objectformat", "core.filemode", "core.symlinks",
	"core.ignorecase", "core.precomposeunicode", "core.autocrlf", "core.eol", "core.safecrlf", "core.checkstat",
	"core.trustctime", "core.protecthfs", "core.protectntfs"}

// privateDir makes the sync's own git folder: HEAD (set before each run),
// an empty refs folder and treeKeys of the checked config.
func (s *syncer) privateDir(conf map[string]string) error {
	s.gd = filepath.Join(s.tmp, "gd")
	if err := os.MkdirAll(filepath.Join(s.gd, "refs"), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	for _, k := range treeKeys {
		v, ok := conf[k]
		if !ok {
			continue
		}
		sec, name, _ := strings.Cut(k, ".")
		v = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "").Replace(v)
		fmt.Fprintf(&b, "[%s]\n\t%s = \"%s\"\n", sec, name, v)
	}
	return os.WriteFile(filepath.Join(s.gd, "config"), []byte(b.String()), 0o600)
}

// tree runs git on the folder's files from the sync's own git folder,
// HEAD there at head (the commit the folder is on; "" for none yet).
func (s *syncer) tree(ctx context.Context, head string, args ...string) (string, error) {
	if !s.same() {
		return "", errChanged
	}
	if handover.Busy(ctx) {
		s.busy = true
		return "", errBusy
	}
	if len(args) > 0 && args[0] == "read-tree" {
		// The index may have changed since newSyncer checked it (an agent
		// or a hand-run git in the folder): checked again right before git
		// writes files by it. Not watched instead: read-tree itself
		// rewrites the index, and that would stop every sync.
		if err := safegit.CheckIndex(func(max int, a ...string) ([]byte, bool, error) {
			return s.r.ExecCut(ctx, s.dir, s.env, max, a...)
		}); err != nil {
			return "", err
		}
	}
	ref := head
	if head == "" {
		ref = "ref: refs/heads/none"
	}
	if err := os.WriteFile(filepath.Join(s.gd, "HEAD"), []byte(ref+"\n"), 0o600); err != nil {
		return "", err
	}
	r := s.r
	r.Timeout = quick
	if len(args) > 0 && args[0] == "read-tree" {
		s.wrote = true
	}
	out, err := r.Exec(ctx, s.dir, s.treeEnv, 1<<20, append([]string{"--no-lazy-fetch", "--attr-source=" + s.empty}, args...)...)
	if !s.same() {
		return "", errChanged
	}
	return strings.TrimSpace(string(out)), err
}

// git runs git in the folder; the output trimmed. Attributes come from
// the empty tree (no .gitattributes picks a filter or driver), and nothing
// runs once the watched files changed: checked before and after each run.
func (s *syncer) git(ctx context.Context, limit time.Duration, args ...string) (string, error) {
	if !s.same() {
		return "", errChanged
	}
	if handover.Busy(ctx) {
		s.busy = true
		return "", errBusy
	}
	r := s.r
	r.Timeout = limit
	out, err := r.Exec(ctx, s.dir, s.env, 1<<20, append([]string{"--no-lazy-fetch", "--attr-source=" + s.empty}, args...)...)
	if !s.same() {
		return "", errChanged
	}
	return strings.TrimSpace(string(out)), err
}

// last is git for Sync's last run, which writes the config itself (a new
// branch's upstream): checked before, and the config it leaves taken as
// seen, since no git runs after it.
func (s *syncer) last(ctx context.Context, args ...string) error {
	if !s.same() {
		return errChanged
	}
	if handover.Busy(ctx) {
		s.busy = true
		return errBusy
	}
	r := s.r
	r.Timeout = quick
	_, err := r.Exec(ctx, s.dir, s.env, 1<<20, append([]string{"--no-lazy-fetch", "--attr-source=" + s.empty}, args...)...)
	s.seen = snapshot(s.rd, s.gd)
	return err
}

// fetchURL: https://, ssh:// or user@host:path; nothing else is fetched from.
func fetchURL(u string) bool {
	switch {
	case u == "" || strings.HasPrefix(u, "-") || strings.ContainsAny(u, " \t\n\r\x00"):
		return false
	case strings.HasPrefix(u, "https://"), strings.HasPrefix(u, "ssh://"):
		return true
	case strings.Contains(u, "://") || strings.Contains(u, "::"):
		return false
	}
	host, path, ok := strings.Cut(u, ":") // scp-like: [user@]host:path
	return ok && host != "" && path != "" && !strings.Contains(host, "/")
}

// Sync puts folder on the commit w names, fetching it first from origin
// when the folder doesn't have it. It only fast-forwards: the branch
// checked out, when it is the agent's; else a branch of that name here
// that is behind the commit; else a new branch, only when origin's branch
// is at the commit exactly. It never touches a folder with changes of its
// own, and checks a move can be done before it changes anything: when it
// can't, the folder is left as it is, and the sentence says where the
// work is.
func Sync(ctx context.Context, folder string, w handover.Work, from string) string {
	where := w.Commit
	if len(where) > 12 {
		where = where[:12]
	}
	if w.Branch != "" {
		where = w.Branch + " at " + where
	}
	if w.Commit == "" {
		return "the folder on " + from + " isn't in a git repository, so only the conversation moved"
	}
	var s *syncer
	left := func(why string) string {
		if s != nil && s.changed {
			why = errChanged.Error() + " (something else wrote to it), and git stopped"
		} else if s != nil && s.busy {
			why = errBusy.Error() + ", and git stopped"
		}
		if s != nil && s.partly {
			lock := ""
			if s.locked {
				lock = "; git left " + filepath.Join(s.rd.GitDir, "index.lock") + ", which goes once no git runs there"
			}
			return why + ", and its files couldn't all be put back (git status shows what changed" + lock + "): the agent's work is on " + where + " (from " + from + ")"
		}
		return why + ", so it was left as it is: the agent's work is on " + where + " (from " + from + ")"
	}
	s, ok, err := newSyncer(ctx, folder)
	if !ok && err == nil {
		return left("the folder here isn't in a git repository")
	}
	if err != nil {
		return left("git wasn't run here: " + err.Error())
	}
	defer s.close()
	if w.Branch != "" && !safeName(w.Branch) {
		return left("its branch name isn't one git takes here")
	}
	if _, err := s.git(ctx, quick, "check-ref-format", "--branch", "x"); err != nil {
		return left("git doesn't run here (" + err.Error() + ")")
	}
	has := func() bool {
		_, err := s.git(ctx, quick, "cat-file", "-e", w.Commit+"^{commit}")
		return err == nil
	}
	fetched := false
	fetch := func() string {
		if fetched {
			return ""
		}
		fetched = true
		if !fetchURL(s.url) {
			return "origin here isn't an https or ssh URL, so nothing was fetched"
		}
		args := []string{"fetch", "--quiet", "--no-recurse-submodules", "--no-tags", "--", s.url}
		if w.Branch != "" {
			args = append(args, "+refs/heads/"+w.Branch+":refs/remotes/origin/"+w.Branch)
		}
		if _, err := s.git(ctx, 2*time.Minute, args...); err != nil {
			return "git fetch here failed (" + err.Error() + ")"
		}
		return ""
	}
	// Runs on the repository's own git folder only read or move refs and
	// fetch; every run that reads or writes the folder's files is a tree
	// run, on the sync's own git folder.
	head, _ := s.git(ctx, quick, "rev-parse", "--verify", "--quiet", "HEAD")
	if status, err := s.tree(ctx, head, "status", "--porcelain", "--untracked-files=no"); err != nil || status != "" {
		return left("the folder here has changes of its own")
	}
	if !has() {
		if why := fetch(); why != "" {
			return left(why)
		}
		if !has() {
			return left("the commit isn't here even after git fetch (is it pushed?)")
		}
	}
	cur, _ := s.git(ctx, quick, "symbolic-ref", "--short", "-q", "HEAD")
	behind := func(rev string) bool {
		_, err := s.git(ctx, quick, "merge-base", "--is-ancestor", rev, w.Commit)
		return err == nil
	}
	msg := "agents deck: handover from " + from
	// move puts the folder's files on the commit (a two-way merge from
	// head, which keeps nothing of its own: the folder is clean), then ref
	// on it, from old ("" while it doesn't exist): put back when the ref
	// moved meanwhile.
	move := func(ref, old string) string {
		s.wrote = false
		args := []string{"read-tree", "-m", "-u", w.Commit}
		if head != "" {
			args = []string{"read-tree", "-m", "-u", head, w.Commit}
		}
		if _, err := s.tree(ctx, head, args...); err != nil {
			// git may have written files before it failed (a time limit):
			// put back on head, as after a failed update-ref.
			putBack(ctx, s, w.Commit, head)
			return "git read-tree failed (" + err.Error() + ")"
		}
		if _, err := s.git(ctx, quick, "update-ref", "-m", msg, ref, w.Commit, old); err != nil {
			putBack(ctx, s, w.Commit, head)
			return "git update-ref failed (" + err.Error() + ")"
		}
		return ""
	}
	switch {
	case w.Branch == "":
		if head != w.Commit {
			return left("the agent's folder wasn't on a branch there")
		}
	case cur == w.Branch:
		if head == w.Commit {
			break
		}
		if !behind("HEAD") {
			return left("branch " + w.Branch + " here can't fast-forward to it")
		}
		if why := move("refs/heads/"+w.Branch, head); why != "" {
			return left(why)
		}
	default:
		local, _ := s.git(ctx, quick, "rev-parse", "--verify", "--quiet", "refs/heads/"+w.Branch)
		if local != "" {
			if !behind("refs/heads/" + w.Branch) {
				return left("branch " + w.Branch + " here can't fast-forward to it")
			}
			if local != w.Commit {
				if why := move("refs/heads/"+w.Branch, local); why != "" {
					return left(why)
				}
			} else if head != w.Commit {
				s.wrote = false
				if _, err := s.tree(ctx, head, append([]string{"read-tree", "-m", "-u"}, nonEmpty(head, w.Commit)...)...); err != nil {
					putBack(ctx, s, w.Commit, head)
					return left("git read-tree failed (" + err.Error() + ")")
				}
			}
			if _, err := s.git(ctx, quick, "symbolic-ref", "-m", msg, "HEAD", "refs/heads/"+w.Branch); err != nil {
				// The files are on the commit, HEAD still on the branch it
				// was: files back, and the branch back where it was.
				putBack(ctx, s, w.Commit, head)
				if local != w.Commit {
					if _, err := s.git(ctx, quick, "update-ref", "--no-deref", "-m", msg, "refs/heads/"+w.Branch, local, w.Commit); err != nil {
						s.partly = true
					}
				}
				return left("git symbolic-ref failed (" + err.Error() + ")")
			}
			break
		}
		remote, _ := s.git(ctx, quick, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+w.Branch)
		if remote != w.Commit {
			if why := fetch(); why == "" {
				remote, _ = s.git(ctx, quick, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+w.Branch)
			}
		}
		if remote != w.Commit {
			return left("there is no branch " + w.Branch + " here, and origin's isn't at that commit")
		}
		if why := move("refs/heads/"+w.Branch, ""); why != "" {
			return left(why)
		}
		if _, err := s.git(ctx, quick, "symbolic-ref", "-m", msg, "HEAD", "refs/heads/"+w.Branch); err != nil {
			// Files back, and the branch just made taken out again.
			putBack(ctx, s, w.Commit, head)
			if _, err := s.git(ctx, quick, "update-ref", "--no-deref", "-d", "refs/heads/"+w.Branch, w.Commit); err != nil {
				s.partly = true
			}
			return left("git symbolic-ref failed (" + err.Error() + ")")
		}
		if err := s.last(ctx, "branch", "--quiet", "--set-upstream-to=origin/"+w.Branch, w.Branch); err != nil {
			return left("git branch --set-upstream-to failed (" + err.Error() + ")")
		}
	}
	if !s.same() {
		return left("")
	}
	return "the folder here is on " + where + ", as it was on " + from
}

// putBack puts the folder's files back from the commit a failed move was
// putting it on (to) to head, where its ref still is: a clean folder, on
// head or wholly on to (a read-tree that wrote before it failed), is put
// back. Nothing is done when no read-tree ran git (refused before it: no
// file changed). One git can't put back (something else wrote to it, or
// it has no commit yet) is marked partly, for Sync to say so, and locked
// when git left its index.lock.
func putBack(ctx context.Context, s *syncer, to, head string) {
	if !s.wrote {
		return
	}
	if head != "" {
		if _, err := s.tree(ctx, to, "read-tree", "-m", "-u", to, head); err == nil {
			if st, err := s.tree(ctx, head, "status", "--porcelain", "--untracked-files=no"); err == nil && st == "" {
				return
			}
		}
	}
	s.partly = true
	if _, err := os.Lstat(filepath.Join(s.rd.GitDir, "index.lock")); err == nil {
		s.locked = true
	}
}

// nonEmpty is the revisions given that aren't "".
func nonEmpty(revs ...string) []string {
	var out []string
	for _, r := range revs {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

// Git is this package as the agent service asks for it (agent.GitWork).
type Git struct{}

func (Git) State(ctx context.Context, folder string) (handover.Work, error) {
	return State(ctx, folder)
}
func (Git) Sync(ctx context.Context, folder string, w handover.Work, from string) string {
	return Sync(ctx, folder, w, from)
}

// CommonDir is the git common folder of the repository folder is in
// (resolved; a linked worktree gives its main repository's): ok false
// outside a repository. git doesn't run.
func CommonDir(folder string) (string, bool) {
	root, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", false
	}
	rd, ok, err := safegit.FindRepo(root)
	if !ok || err != nil {
		return "", false
	}
	return rd.Common, true
}
