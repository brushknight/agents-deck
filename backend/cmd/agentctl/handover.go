package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
)

const handoverUsage = "usage: agentctl handover <agent> [--folder <path>] [--account <name>] [--force] [--yes]"

// handoverArgs are agentctl handover's arguments, flags in any order
// before or after the agent.
type handoverArgs struct {
	agent, folder, account string
	force, yes             bool
}

// parseHandover reads agentctl handover's arguments; flags go anywhere.
func parseHandover(args []string) (handoverArgs, error) {
	var h handoverArgs
	fs := flag.NewFlagSet("handover", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&h.folder, "folder", "", "the folder here to resume it in (default: its project's folder here)")
	fs.StringVar(&h.account, "account", "", "the Claude account here (default: the default one)")
	fs.BoolVar(&h.force, "force", false, "move it even with work that isn't pushed, which stays behind")
	fs.BoolVar(&h.yes, "yes", false, "move it; without --yes, only the plan is printed")
	if err := fs.Parse(reorder(args, map[string]bool{"--folder": true, "-folder": true, "--account": true, "-account": true})); err != nil || fs.NArg() != 1 {
		return h, errors.New(handoverUsage + "\n" + handoverNotHandoff)
	}
	h.agent = fs.Arg(0)
	return h, nil
}

// handoverTimeout is how long agentctl waits for a move: a long
// conversation takes minutes to pack, send and unpack.
const handoverTimeout = 3 * time.Hour

// handoverCmd: agentctl handover <agent> [--folder <path>] [--account
// <name>] [--force] [--yes]: another machine's Claude agent moves here
// (POST /admin/v1/agents/{id}/handover). It always prints the plan first
// (the folder here, the conversation's size, where its work stands) and
// every reason the move would be refused; without --yes it stops there.
func handoverCmd(args []string) error {
	h, err := parseHandover(args)
	if err != nil {
		return err
	}
	a, err := resolve(h.agent, "handover")
	if err != nil {
		return fmt.Errorf("%w\n%s", err, handoverNotHandoff)
	}
	if !strings.Contains(a.ID, "@") {
		return errors.New(a.ID + " runs on this machine already: name another machine's agent")
	}
	if h.folder != "" {
		if abs, err := filepath.Abs(h.folder); err == nil {
			h.folder = abs
		}
	}
	path := "/admin/v1/agents/" + url.PathEscape(a.ID) + "/handover"
	var planned struct{ Plan *plannedMove }
	body := map[string]any{"folder": h.folder, "account": h.account, "force": h.force, "plan": true}
	if err := callTimeout("POST", path, body, &planned, time.Minute); err != nil {
		return err
	}
	pl := planned.Plan
	if pl == nil {
		return errors.New("the service here is too old to say what a handover would do: restart it")
	}
	fmt.Print(pl.text(shown(a.ID), shown(a.Cwd), shown(a.Machine)))
	if len(pl.Refused) > 0 {
		return errors.New("it can't move now; nothing changed")
	}
	if !h.yes {
		fmt.Println("Nothing moved. Run again with --yes to move it.")
		return nil
	}
	fmt.Printf("Moving it: its Claude stops on %s first. A long conversation takes a few minutes.\n", shown(pl.From))
	var res struct{ ID, From, Work, Left string }
	body = map[string]any{"folder": pl.Folder, "account": h.account, "force": h.force, "yes": true}
	done := make(chan error, 1)
	go func() { done <- callTimeout("POST", path, body, &res, handoverTimeout) }()
	if err := watchHandover(a.ID, done, os.Stdout); err != nil {
		return err
	}
	fmt.Printf("%s is here now as %s (from %s)\n", shown(a.ID), shown(res.ID), shown(res.From))
	if res.Work != "" {
		fmt.Println(shown(res.Work))
	}
	if res.Left != "" {
		fmt.Println(shown(res.Left))
	}
	return nil
}

// plannedMove is the plan the service gives (agentsvc.Planned).
type plannedMove struct {
	From     string
	Folder   string
	Files    int
	Bytes    int64
	Estimate int64
	Free     int64
	Work     handover.Work
	Refused  []string
}

// text is the plan as agentctl prints it.
func (p plannedMove) text(id, cwd, machine string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (in %s on %s) would move here\n", id, cwd, machine)
	folder := shown(p.Folder)
	if folder == "" {
		folder = "none yet"
	}
	fmt.Fprintf(&b, "  folder here    %s\n", folder)
	if p.Files > 0 {
		size := fmt.Sprintf("%d files, %s", p.Files, handover.Size(p.Bytes))
		if p.Estimate > 0 {
			size += fmt.Sprintf(" (about %s to send)", handover.Size(p.Estimate))
		}
		fmt.Fprintf(&b, "  conversation   %s\n", size)
	}
	if p.Free > 0 {
		fmt.Fprintf(&b, "  free disk here %s\n", handover.Size(p.Free))
	}
	if w := p.Work; w.Branch != "" || w.Commit != "" {
		at := shown(w.Branch)
		if c := shown(w.Commit); len(c) >= 7 {
			at += " at " + c[:7]
		}
		state := "pushed"
		if w.Unpushed != "" {
			state = "not all pushed: " + shown(w.Unpushed)
		}
		fmt.Fprintf(&b, "  work           %s, %s\n", strings.TrimSpace(at), state)
	}
	if len(p.Refused) > 0 {
		b.WriteString("It can't move:\n")
		for _, r := range p.Refused {
			fmt.Fprintf(&b, "  - %s\n", shown(r))
		}
	}
	return b.String()
}

// handoverNotHandoff and handoffNotHandover tell the two commands apart:
// they differ by two letters and do different things.
const (
	handoverNotHandoff = "(handover moves another machine's agent here; to continue an agent in another Claude account, use agentctl handoff)"
	handoffNotHandover = "(handoff continues an agent in another Claude account; to move another machine's agent here, use agentctl handover)"
)

// shown is words from the service, maybe from another machine, made safe
// to print: no control characters, so no escape sequences.
func shown(s string) string { return machinerule.CleanWords(s, 0) }
