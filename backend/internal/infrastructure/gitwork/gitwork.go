// Package gitwork is how an agent's work moves between machines: through
// git (domain/handover). The machine an agent leaves says which branch and
// commit its folder is on and whether everything is pushed; the machine
// it moves to fetches and puts its own folder on that commit, when it
// can do so without touching changes of its own. Git runs with no
// prompts and no hooks, with a time limit, as the user the deck runs as.
package gitwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// run runs git in dir with args and gives its trimmed output.
func run(ctx context.Context, limit time.Duration, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	full := append([]string{"-C", dir, "-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=", "GCM_INTERACTIVE=never")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(out.String()), nil
}

const quick = 20 * time.Second

// State is where the work in folder stands: its branch and commit, the
// upstream, and what isn't pushed yet. A folder that isn't in a git
// repository gives an empty Work and no error.
func State(ctx context.Context, folder string) (handover.Work, error) {
	if in, err := run(ctx, quick, folder, "rev-parse", "--is-inside-work-tree"); err != nil || in != "true" {
		return handover.Work{}, nil
	}
	var w handover.Work
	commit, err := run(ctx, quick, folder, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return handover.Work{Unpushed: "the repository has no commit yet"}, nil
	}
	w.Commit = commit
	w.Branch, _ = run(ctx, quick, folder, "symbolic-ref", "--short", "-q", "HEAD")
	status, err := run(ctx, quick, folder, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return w, err
	}
	var why []string
	if status != "" {
		why = append(why, fmt.Sprintf("%d changed files not committed", len(strings.Split(status, "\n"))))
	}
	if w.Branch == "" {
		why = append(why, "not on a branch")
	} else if up, err := run(ctx, quick, folder, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"); err != nil {
		why = append(why, "branch "+w.Branch+" has no upstream")
	} else {
		w.Upstream = up
		if n, err := run(ctx, quick, folder, "rev-list", "--count", "@{u}..HEAD"); err == nil && n != "0" {
			why = append(why, n+" commits not pushed to "+up)
		}
	}
	w.Unpushed = strings.Join(why, ", ")
	return w, nil
}

// Sync puts folder on the commit w names, fetching it first when the
// folder doesn't have it. It never touches a folder with changes of its
// own, and never moves a branch other than by fast-forward: in those
// cases, and when the folder isn't a repository, it leaves the folder as
// it is and says where the work is. It gives a sentence for the person
// who moved the agent.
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
	if in, err := run(ctx, quick, folder, "rev-parse", "--is-inside-work-tree"); err != nil || in != "true" {
		return left("the folder here isn't in a git repository")
	}
	has := func() bool {
		_, err := run(ctx, quick, folder, "cat-file", "-e", w.Commit+"^{commit}")
		return err == nil
	}
	if !has() {
		if _, err := run(ctx, 2*time.Minute, folder, "fetch", "--quiet", "--no-recurse-submodules"); err != nil {
			return left("git fetch here failed (" + err.Error() + ")")
		}
		if !has() {
			return left("the commit isn't here even after git fetch (is it pushed?)")
		}
	}
	if status, err := run(ctx, quick, folder, "status", "--porcelain", "--untracked-files=no"); err != nil || status != "" {
		return left("the folder here has changes of its own")
	}
	head, _ := run(ctx, quick, folder, "rev-parse", "HEAD")
	cur, _ := run(ctx, quick, folder, "symbolic-ref", "--short", "-q", "HEAD")
	switch {
	case w.Branch == "":
		if head != w.Commit {
			if _, err := run(ctx, quick, folder, "switch", "--detach", "--quiet", w.Commit); err != nil {
				return left("git switch failed (" + err.Error() + ")")
			}
		}
	case cur == w.Branch:
	default:
		if _, err := run(ctx, quick, folder, "rev-parse", "--verify", "--quiet", "refs/heads/"+w.Branch); err == nil {
			if _, err := run(ctx, quick, folder, "switch", "--quiet", w.Branch); err != nil {
				return left("git switch failed (" + err.Error() + ")")
			}
		} else if _, err := run(ctx, quick, folder, "switch", "--quiet", "-c", w.Branch, w.Commit); err != nil {
			return left("git switch failed (" + err.Error() + ")")
		} else if w.Upstream != "" {
			_, _ = run(ctx, quick, folder, "branch", "--quiet", "--set-upstream-to="+w.Upstream)
		}
	}
	if w.Branch != "" {
		if head, _ = run(ctx, quick, folder, "rev-parse", "HEAD"); head != w.Commit {
			if _, err := run(ctx, quick, folder, "merge", "--ff-only", "--quiet", w.Commit); err != nil {
				return left("branch " + w.Branch + " here can't fast-forward to it")
			}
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
