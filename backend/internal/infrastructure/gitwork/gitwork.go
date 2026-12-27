// Package gitwork is how an agent's work moves between machines: through
// git (domain/handover). The machine an agent leaves says which branch and
// commit its folder is on and whether everything is pushed; the machine
// it moves to fetches and fast-forwards its own folder to that commit,
// when it can do so without touching changes of its own.
//
// Neither side lets the folder's own git configuration run a program.
// State only reads, through a private git folder (safegit.go): none of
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
	r := reader{Timeout: quick}
	g, ok, err := r.safe(ctx, root)
	if !ok {
		return handover.Work{}, nil
	}
	if err != nil {
		return handover.Work{}, err
	}
	defer g.close()
	if g.head == "" {
		return handover.Work{Unpushed: "the repository has no commit yet"}, nil
	}
	w := handover.Work{Commit: g.head, Branch: g.branch}
	status, _, err := g.run(ctx, 1<<20, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return w, err
	}
	var why []string
	if s := strings.TrimSpace(string(status)); s != "" {
		why = append(why, fmt.Sprintf("%d changed files not committed", len(strings.Split(s, "\n"))))
	}
	if w.Branch == "" {
		why = append(why, "not on a branch")
	} else if up, id := g.upstream(ctx, w.Branch); up == "" {
		why = append(why, "branch "+w.Branch+" has no upstream")
	} else {
		w.Upstream = up
		if id == "" {
			why = append(why, "branch "+w.Branch+" isn't on "+up+" yet")
		} else if n, _, err := g.run(ctx, 64, "rev-list", "--count", id+".."+g.head); err == nil && strings.TrimSpace(string(n)) != "0" {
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
func (g *safeGit) upstream(ctx context.Context, branch string) (name, id string) {
	get := func(key string) string {
		out, err := g.r.exec(ctx, g.tmp, append(g.r.bareEnv(g.tmp), "GIT_CEILING_DIRECTORIES="+filepath.Dir(g.tmp)), 4096,
			"config", "--file", filepath.Join(g.tmp, "repo-config"), "--no-includes", "--get", key)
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
	id, _ = readRef(g.rd, "refs/remotes/"+name, g.format)
	return name, id
}

// safeName: a remote or branch name with nothing odd in it.
func safeName(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && !strings.Contains(s, "..") && !strings.ContainsAny(s, " \\\x00:~^?*[\x7f") &&
		!strings.HasSuffix(s, ".lock") && !strings.HasSuffix(s, "/") && !strings.HasPrefix(s, "/")
}

// readRef is the commit id ref names, loose or packed ("" when there is
// no such ref).
func readRef(rd repoDirs, ref, format string) (string, error) {
	if b, err := readFile(rd.common, filepath.FromSlash(ref), maxSmall); err == nil {
		id := strings.TrimSpace(string(b))
		if !isHash(id, format) {
			return "", errUnsafe
		}
		return id, nil
	}
	b, err := readFile(rd.common, "packed-refs", maxPacked)
	if err != nil {
		return "", nil
	}
	for _, l := range strings.Split(string(b), "\n") {
		hash, name, ok := strings.Cut(strings.TrimSpace(l), " ")
		if ok && name == ref && isHash(hash, format) {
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
	r      reader
	dir    string
	tmp    string // an empty HOME
	env    []string
	url    string // origin's URL, read once
	common string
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
	rd, ok, err := repoOf(root)
	if !ok {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, errUnsafe
	}
	r := reader{Timeout: quick}
	if v, err := r.exec(ctx, "", nil, 256, "version"); err != nil || !gitVersionOK(string(v)) {
		return nil, true, errors.New("git here is older than 2.44")
	}
	for _, d := range []string{rd.gitDir, rd.common} {
		if _, err := os.Lstat(filepath.Join(d, "info", "attributes")); !errors.Is(err, os.ErrNotExist) {
			return nil, true, errors.New("the repository has a .git/info/attributes file, which can name programs for git to run")
		}
	}
	tmp, err := os.MkdirTemp("", "agents-deck-git-")
	if err != nil {
		return nil, true, err
	}
	s := &syncer{r: r, dir: root, tmp: tmp, common: rd.common}
	if err := os.MkdirAll(filepath.Join(tmp, "home"), 0o700); err != nil {
		s.close()
		return nil, true, err
	}
	conf := map[string]string{}
	for _, f := range [][2]string{{rd.common, "config"}, {rd.gitDir, "config.worktree"}} {
		b, err := readFile(f[0], f[1], maxConfig)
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
		list, err := r.exec(ctx, tmp, append(r.bareEnv(tmp), "GIT_CEILING_DIRECTORIES="+filepath.Dir(tmp)), maxConfig, "config", "--file", snap, "--no-includes", "--list", "-z")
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
	s.env = append(r.bareEnv(tmp), "GIT_CONFIG_COUNT="+strconv.Itoa(len(syncFixed)))
	for i, p := range syncFixed {
		s.env = append(s.env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, p[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, p[1]))
	}
	return s, true, nil
}

func (s *syncer) close() { _ = os.RemoveAll(s.tmp) }

// git runs git in the folder; the output trimmed.
func (s *syncer) git(ctx context.Context, limit time.Duration, args ...string) (string, error) {
	r := s.r
	r.Timeout = limit
	out, err := r.exec(ctx, s.dir, s.env, 1<<20, append([]string{"--no-lazy-fetch"}, args...)...)
	return strings.TrimSpace(string(out)), err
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
	left := func(why string) string {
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
	if status, err := s.git(ctx, quick, "status", "--porcelain", "--untracked-files=no"); err != nil || status != "" {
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
	head, _ := s.git(ctx, quick, "rev-parse", "HEAD")
	cur, _ := s.git(ctx, quick, "symbolic-ref", "--short", "-q", "HEAD")
	behind := func(rev string) bool {
		_, err := s.git(ctx, quick, "merge-base", "--is-ancestor", rev, w.Commit)
		return err == nil
	}
	ff := func() string {
		if head, _ := s.git(ctx, quick, "rev-parse", "HEAD"); head == w.Commit {
			return ""
		}
		if _, err := s.git(ctx, quick, "merge", "--ff-only", "--quiet", w.Commit); err != nil {
			return "git merge --ff-only failed (" + err.Error() + ")"
		}
		return ""
	}
	switch {
	case w.Branch == "":
		if head != w.Commit {
			return left("the agent's folder wasn't on a branch there")
		}
	case cur == w.Branch:
		if !behind("HEAD") {
			return left("branch " + w.Branch + " here can't fast-forward to it")
		}
		if why := ff(); why != "" {
			return left(why)
		}
	default:
		local, _ := s.git(ctx, quick, "rev-parse", "--verify", "--quiet", "refs/heads/"+w.Branch)
		if local != "" {
			if !behind("refs/heads/" + w.Branch) {
				return left("branch " + w.Branch + " here can't fast-forward to it")
			}
			if _, err := s.git(ctx, quick, "switch", "--quiet", w.Branch); err != nil {
				return left("git switch failed (" + err.Error() + ")")
			}
			if why := ff(); why != "" {
				return left(why)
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
		if _, err := s.git(ctx, quick, "switch", "--quiet", "-c", w.Branch, "--track", "origin/"+w.Branch); err != nil {
			return left("git switch failed (" + err.Error() + ")")
		}
	}
	return "the folder here is on " + where + ", as it was on " + from
}

// Git is this package as the agent service asks for it (agent.GitWork).
type Git struct{}

func (Git) State(ctx context.Context, folder string) (handover.Work, error) {
	return State(ctx, folder)
}
func (Git) Sync(ctx context.Context, folder string, w handover.Work, from string) string {
	return Sync(ctx, folder, w, from)
}
