package resultsfs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	port "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// safeGit runs git in one folder with every setting that could run a
// program turned off: the fixed ones below, and each program-valued key the
// repository's configuration has (its own, an included file's, the user's
// and the system's), read first with git config --list --includes and set
// to nothing for this run (GIT_CONFIG_COUNT, which takes any key as it is).
// Attributes come from the empty tree (--attr-source, git 2.40 and later)
// and no attributes file, so the folder's .gitattributes picks no filter or
// diff driver. A git older than 2.40 can't do that: it isn't run (ErrUnsafeRepo).
type safeGit struct {
	r     Reader
	dir   string
	empty string   // the empty tree's id in this repository's hash
	env   []string // GIT_CONFIG_COUNT and its keys
}

// fixedConfig is set on every run, whatever the repository says.
var fixedConfig = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
	{"core.attributesFile", os.DevNull},
	{"core.quotePath", "false"},
	{"core.pager", "cat"},
	{"diff.external", ""},
	{"color.ui", "false"},
	{"submodule.recurse", "false"},
	{"status.submoduleSummary", "false"},
	{"diff.ignoreSubmodules", "all"},
}

// programKey: the value a program-valued key gets for a run, ok false for
// a key that runs nothing. Keys come as git lists them: section and name
// in lower case, the subsection as written.
func programKey(key string) (value string, ok bool) {
	sec, rest, _ := strings.Cut(key, ".")
	name := rest
	if i := strings.LastIndexByte(rest, '.'); i >= 0 {
		name = rest[i+1:]
	}
	switch {
	case sec == "filter" && name == "required":
		return "false", true
	case sec == "filter" && (name == "clean" || name == "smudge" || name == "process"):
		return "", true
	case sec == "diff" && (name == "command" || name == "textconv"):
		return "", true
	case sec == "core" && name == "fsmonitor":
		return "false", true
	case sec == "core" && name == "hookspath":
		return os.DevNull, true
	case sec == "core" && (name == "pager" || name == "editor" || name == "sshcommand" || name == "askpass" || name == "alternaterefscommand"):
		return "", true
	case sec == "pager", sec == "alias":
		return "", true
	case sec == "credential" && name == "helper":
		return "", true
	case sec == "gpg" && name == "program", sec == "merge" && name == "driver":
		return "", true
	case sec == "uploadpack" && name == "packobjectshook", sec == "sequence" && name == "editor":
		return "", true
	case name == "command" || name == "cmd" || name == "program" || name == "hook" || name == "helper":
		return "", true // anything else named like a program
	}
	return "", false
}

// gitVersionOK: git is 2.40 or later (--attr-source).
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
	return err1 == nil && err2 == nil && (major > 2 || major == 2 && minor >= 40)
}

// safe readies git for dir, which is in a repository: ErrUnsafeRepo when
// git is too old or a key can't be read.
func (r Reader) safe(ctx context.Context, dir string) (*safeGit, error) {
	g := &safeGit{r: r, dir: dir}
	v, err := r.exec(ctx, "", nil, 256, "version")
	if err != nil || !gitVersionOK(string(v)) {
		return nil, port.ErrUnsafeRepo
	}
	list, err := r.exec(ctx, dir, nil, 1<<20, "config", "--list", "--includes", "-z")
	if err != nil {
		return nil, port.ErrUnsafeRepo
	}
	pairs := append([][2]string{}, fixedConfig...)
	for _, e := range strings.Split(string(list), "\x00") {
		key, _, _ := strings.Cut(e, "\n")
		if key == "" {
			continue
		}
		if val, ok := programKey(key); ok {
			pairs = append(pairs, [2]string{key, val})
		}
	}
	g.env = []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(pairs))}
	for i, p := range pairs {
		g.env = append(g.env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, p[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, p[1]))
	}
	empty, err := r.exec(ctx, dir, g.env, 256, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return nil, port.ErrUnsafeRepo
	}
	g.empty = strings.TrimSpace(string(empty))
	return g, nil
}

// run runs git with the settings off and attributes from the empty tree.
func (g *safeGit) run(ctx context.Context, max int, args ...string) ([]byte, bool, error) {
	return g.r.execCut(ctx, g.dir, g.env, max, append([]string{"--attr-source=" + g.empty}, args...)...)
}

func (r Reader) exec(ctx context.Context, dir string, env []string, max int, args ...string) ([]byte, error) {
	out, _, err := r.execCut(ctx, dir, env, max, args...)
	return out, err
}

// execCut runs git (in dir, unless "") and gives at most max bytes of its
// output (cut true when there was more).
func (r Reader) execCut(ctx context.Context, dir string, env []string, max int, args ...string) (out []byte, cut bool, err error) {
	t := r.Timeout
	if t == 0 {
		t = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	full := args
	if dir != "" {
		full = append([]string{"-C", dir}, args...)
	}
	cmd := exec.CommandContext(ctx, r.git(), full...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_CONFIG_COUNT=0", "GIT_EXTERNAL_DIFF=", "GIT_PAGER=cat")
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
		if len(args) > 0 {
			name = args[0]
		}
		return out, cut, fmt.Errorf("git %s: %v: %s", name, err, strings.TrimSpace(errb.String()))
	}
	return out, cut, nil
}
