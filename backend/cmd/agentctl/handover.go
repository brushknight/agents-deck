package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"

	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
)

// handoverCmd: agentctl handover <agent> [--folder <path>] [--account
// <name>] [--force]: another machine's Claude agent moves here (POST
// /admin/v1/agents/{id}/handover).
func handoverCmd(args []string) error {
	fs := flag.NewFlagSet("handover", flag.ExitOnError)
	folder := fs.String("folder", "", "the folder here to resume it in (default: its project's folder here)")
	account := fs.String("account", "", "the Claude account here (default: the default one)")
	force := fs.Bool("force", false, "move it even with work that isn't pushed, which stays behind")
	_ = fs.Parse(reorder(args, map[string]bool{"folder": true, "account": true}))
	if fs.NArg() != 1 {
		return errors.New("usage: agentctl handover <agent> [--folder <path>] [--account <name>] [--force]")
	}
	a, err := resolve(fs.Arg(0), "handover")
	if err != nil {
		return err
	}
	if !strings.Contains(a.ID, "@") {
		return errors.New(a.ID + " runs on this machine already: name another machine's agent")
	}
	var res struct{ ID, From, Work, Left string }
	body := map[string]any{"folder": *folder, "account": *account, "force": *force}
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

// shown is words from the service, maybe from another machine, made safe
// to print: no control characters, so no escape sequences.
func shown(s string) string { return machinerule.CleanWords(s, 0) }
