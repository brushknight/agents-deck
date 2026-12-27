package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"

	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

var accountUsage = `usage:
  agentctl accounts                              the Claude accounts agents can run in
  agentctl account add <name> <folder> <colour>  a Claude config folder (~/.claude is the default one)
  agentctl account default <name>                the account new agents start in
  agentctl account rm <name>
colours: ` + strings.Join(hats.Colors, ", ")

// accountsCmd: agentctl accounts | agentctl account add|default|rm …
func accountsCmd(args []string) error {
	if len(args) == 0 {
		return listAccounts()
	}
	e := local.ConfigEdit{Op: "account-" + args[0]}
	switch args[0] {
	case "add":
		if len(args) != 4 {
			return errors.New(accountUsage)
		}
		e.Name, e.Dir, e.Color = args[1], args[2], args[3]
	case "default", "rm", "remove":
		if len(args) != 2 {
			return errors.New(accountUsage)
		}
		e.Op, e.Name = "account-"+strings.Replace(args[0], "remove", "rm", 1), args[1]
	default:
		return errors.New(accountUsage)
	}
	if _, err := editConfig(e); err != nil {
		return err
	}
	return listAccounts()
}

func find(list []accounts.Account, name string) (int, bool) {
	for i, a := range list {
		if a.Name == name {
			return i, true
		}
	}
	return 0, false
}

func listAccounts() error {
	list := accounts.Configured()
	if len(list) == 0 {
		fmt.Printf("one account: %s (Claude Code's default folder)\n\n", shortHome(accounts.Home()))
		fmt.Println("add accounts to show them on the deck and hand sessions between them:")
		fmt.Println("  agentctl account add personal ~/.claude sky")
		fmt.Println("  agentctl account add work ~/.claude-work yellow")
		return nil
	}
	def := accounts.Default().Name
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tFOLDER\tCOLOUR\t")
	for _, a := range list {
		mark := ""
		if a.Name == def {
			mark = "← new agents"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Name, shortHome(a.Path()), a.Color, mark)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(list) == 1 {
		fmt.Println("\none account: the deck shows accounts once there are two")
	}
	return nil
}

// handoff: agentctl handoff <agent> <account>
func handoff(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: agentctl handoff <id|title> <account>   (continue the session in another Claude account)\n" + handoffNotHandover)
	}
	a, err := resolve(args[0], "handoff")
	if err != nil {
		return fmt.Errorf("%w\n%s", err, handoffNotHandover)
	}
	var res struct{ ID string }
	if err := call("POST", "/v1/agents/"+a.ID+"/handoff", map[string]string{"account": args[1]}, &res); err != nil {
		return err
	}
	if res.ID != a.ID {
		fmt.Printf("%s continues in %s as agent %s (the original keeps its terminal)\n", a.Title, args[1], res.ID)
	} else {
		fmt.Printf("%s continues in %s\n", a.Title, args[1])
	}
	return nil
}

// allSessions lists the Claude sessions of every account, newest first.
// account maps a session id to its account's name (only with accounts set up).
func allSessions() (all []claude.SessionInfo, account map[string]string, err error) {
	account = map[string]string{}
	seen := map[string]bool{}
	var firstErr error
	for _, a := range accounts.List() {
		got, err := claude.ScanSessions(a.ProjectsDir())
		if err != nil {
			if !os.IsNotExist(err) && firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, s := range got {
			if !seen[s.ID] { // handed over: the same session in two accounts, newest first
				seen[s.ID] = true
				all = append(all, s)
				if accounts.InUse() {
					account[s.ID] = a.Name
				}
			} else {
				for i := range all {
					if all[i].ID == s.ID && s.Modified.After(all[i].Modified) {
						all[i] = s
						if accounts.InUse() {
							account[s.ID] = a.Name
						}
					}
				}
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Modified.After(all[j].Modified) })
	if len(all) == 0 && firstErr != nil {
		return nil, nil, firstErr
	}
	return all, account, nil
}

// accountDirs names where sessions are looked up, for "nothing found".
func accountDirs() string {
	var out []string
	for _, a := range accounts.List() {
		out = append(out, shortHome(a.ProjectsDir()))
	}
	return strings.Join(out, ", ")
}
