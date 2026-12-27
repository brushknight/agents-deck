package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// handoverCmd: agentctl handover <agent> [--folder <path>] [--account
// <name>] [--force] [--yes]: another machine's Claude agent moves here
// (POST /admin/v1/agents/{id}/handover). The folder here is said first,
// and asked to confirm unless --yes.
func handoverCmd(args []string) error {
	fs := flag.NewFlagSet("handover", flag.ExitOnError)
	folder := fs.String("folder", "", "the folder here to resume it in (default: its project's folder here)")
	account := fs.String("account", "", "the Claude account here (default: the default one)")
	force := fs.Bool("force", false, "move it even with work that isn't pushed, which stays behind")
	yes := fs.Bool("yes", false, "don't ask to confirm the folder here (for scripts)")
	_ = fs.Parse(reorder(args, map[string]bool{"folder": true, "account": true}))
	if fs.NArg() != 1 {
		return errors.New("usage: agentctl handover <agent> [--folder <path>] [--account <name>] [--force] [--yes]\n" + handoverNotHandoff)
	}
	a, err := resolve(fs.Arg(0), "handover")
	if err != nil {
		return fmt.Errorf("%w\n%s", err, handoverNotHandoff)
	}
	if !strings.Contains(a.ID, "@") {
		return errors.New(a.ID + " runs on this machine already: name another machine's agent")
	}
	to := *folder
	if to != "" {
		if abs, err := filepath.Abs(to); err == nil {
			to = abs
		}
	} else if to, err = projectFolderHere(a); err != nil {
		return err
	}
	fmt.Printf("%s (in %s on %s) resumes here in %s\n", shown(a.ID), shown(a.Cwd), shown(a.Machine), shown(to))
	if !*yes {
		if !stdinIsTerminal() {
			return errors.New("confirm the folder here with --yes, or name it with --folder and --yes")
		}
		if !confirm("Hand it over? Its Claude stops there first. [y/N] ", false) {
			return errors.New("not handed over")
		}
	}
	var res struct{ ID, From, Work, Left string }
	body := map[string]any{"folder": to, "account": *account, "force": *force, "yes": true}
	if err := call("POST", "/admin/v1/agents/"+url.PathEscape(a.ID)+"/handover", body, &res); err != nil {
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

// handoverNotHandoff and handoffNotHandover tell the two commands apart:
// they differ by two letters and do different things.
const (
	handoverNotHandoff = "(handover moves another machine's agent here; to continue an agent in another Claude account, use agentctl handoff)"
	handoffNotHandover = "(handoff continues an agent in another Claude account; to move another machine's agent here, use agentctl handover)"
)

// projectFolderHere is this machine's folder of the project agent a works
// in on its machine (the first, where agents start).
func projectFolderHere(a model.Agent) (string, error) {
	if a.Project == nil {
		return "", errors.New(shown(a.ID) + " isn't in a project: name the folder here with --folder")
	}
	var list struct {
		Projects []struct {
			ID    string
			Paths []string
		}
	}
	if err := adminCall("GET", "/admin/v1/projects", nil, &list); err != nil {
		return "", err
	}
	for _, p := range list.Projects {
		if p.ID == a.Project.ID && len(p.Paths) > 0 {
			return p.Paths[0], nil
		}
	}
	return "", errors.New(shown(a.Project.Name) + " has no folder here: name the folder here with --folder")
}

// shown is words from the service, maybe from another machine, made safe
// to print: no control characters, so no escape sequences.
func shown(s string) string { return machinerule.CleanWords(s, 0) }
