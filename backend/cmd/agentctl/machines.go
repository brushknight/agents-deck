package main

// agentctl machines: the other machines of a multi-node workspace.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

const machinesUsage = `usage: agentctl machines                      the machines of this workspace
       agentctl machines invite               a one-time code for a new machine (5 minutes)
       agentctl machines join <address> <code>  join the workspace of the machine at address
       agentctl machines remove <name>        take a machine out of the workspace, on every member
       agentctl machines leave                take this machine out of the workspace (every member is told)
       agentctl machines waiting              calls waiting for a machine out of reach, and recent answers
       agentctl machines cancel <key>         take a waiting call back before it goes`

func machinesCmd(args []string) error {
	if len(args) == 0 {
		return machinesList()
	}
	switch args[0] {
	case "invite":
		var r struct {
			Name, Code, Port, Fingerprint string
			Expires                       time.Time
		}
		if err := call("POST", "/local/machines/invite", nil, &r); err != nil {
			return err
		}
		fmt.Printf("join code: %s (one use, until %s)\n", r.Code, r.Expires.Local().Format("15:04"))
		fmt.Printf("on the new machine:\n  agentctl machines join <this machine's address>:%s %s\n", r.Port, r.Code)
		fmt.Printf("this machine: %s · CA %s\n", r.Name, r.Fingerprint)
		return nil
	case "join":
		if len(args) != 3 {
			return errors.New(machinesUsage)
		}
		var r struct{ Name, Address, Scope string }
		if err := callTimeout("POST", "/local/machines/join", map[string]string{"address": args[1], "code": args[2]}, &r, 45*time.Second); err != nil {
			return err
		}
		fmt.Printf("joined %s at %s: each machine may %s on the other\n", r.Name, r.Address, scopeWords(r.Scope))
		fmt.Println("the other members are told about this machine and link with it as they can be reached: agentctl machines shows them")
		return nil
	case "remove", "rm":
		if len(args) != 2 {
			return errors.New(machinesUsage)
		}
		var r struct {
			Name string
			Told bool
		}
		if err := callTimeout("POST", "/local/machines/remove", map[string]string{"name": args[1]}, &r, 20*time.Second); err != nil {
			return err
		}
		fmt.Printf("removed %s from the workspace: every member is told and stops letting it in, those out of reach when they are back\n", r.Name)
		if r.Told {
			fmt.Printf("%s was told and leaves the workspace\n", r.Name)
		} else {
			fmt.Printf("%s couldn't be reached: it learns it was removed when it next tries to reach a member\n", r.Name)
		}
		return nil
	case "waiting":
		var r struct{ Outbox []local.OutboxRow }
		if err := call("GET", "/local/outbox", nil, &r); err != nil {
			return err
		}
		any := false
		for _, m := range r.Outbox {
			for i, c := range m.Waiting {
				any = true
				fmt.Printf("%s  waits for %s (%d)  %s %s  asked by %s %s ago\n", c.Key, m.Machine, i+1, c.Method, c.Path, c.By, humanAgo(time.Since(c.At)))
			}
		}
		for _, m := range r.Outbox {
			for _, a := range m.Answers {
				any = true
				fmt.Printf("%s  %s answered %d %s ago%s\n", a.Key, m.Machine, a.Code, humanAgo(time.Since(a.At)), answerError(a.Body))
			}
		}
		if !any {
			fmt.Println("no calls wait for another machine")
		}
		return nil
	case "cancel":
		if len(args) != 2 {
			return errors.New(machinesUsage)
		}
		if err := call("POST", "/local/outbox/cancel", map[string]string{"key": args[1]}, nil); err != nil {
			return err
		}
		fmt.Println("cancelled: it won't be sent")
		return nil
	case "leave":
		var r struct{ Left []string }
		if err := callTimeout("POST", "/local/machines/leave", nil, &r, 60*time.Second); err != nil {
			return err
		}
		if len(r.Left) == 0 {
			fmt.Println("this machine isn't in a workspace")
		} else {
			fmt.Printf("left the workspace: %s\n", strings.Join(r.Left, ", "))
		}
		return nil
	}
	return errors.New(machinesUsage)
}

func machinesList() error {
	var r struct {
		Name     string
		Machines []local.MachineRow
		Members  []local.MemberRow
		Seen     []node.SeenDeck
	}
	if err := call("GET", "/local/machines", nil, &r); err != nil {
		return err
	}
	if len(r.Machines) == 0 && len(r.Members) == 0 {
		fmt.Printf("%s is on its own: agentctl machines invite makes a code for another machine\n", r.Name)
		printSeen(os.Stdout, r.Seen)
		return nil
	}
	defer printSeen(os.Stdout, r.Seen)
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 3, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATUS\tAGENTS\tWAITING\tADDRESS")
	fmt.Fprintf(tw, "%s\tthis machine\t\t\t\n", r.Name)
	for _, m := range r.Machines {
		waiting := ""
		if m.Waiting > 0 {
			waiting = fmt.Sprint(m.Waiting)
		}
		fmt.Fprintf(tw, "%s\t%s\t\t%s\t%s\n", m.Name, machineStatus(m.State, time.Now()), waiting, m.Address)
	}
	for _, m := range r.Members {
		fmt.Fprintf(tw, "%s\t%s\t\t\t\n", m.Name, memberStatus(m))
	}
	return tw.Flush()
}

// memberStatus is the STATUS column for a member this machine isn't linked
// with yet.
func memberStatus(m local.MemberRow) string {
	switch m.State {
	case "joining":
		return "joining (introduced by " + m.By + ")"
	case "expected":
		return "introduced by " + m.By + ", joins when it can reach this machine"
	}
	return "member, not linked here yet"
}

// printSeen lists the decks on the LAN that aren't in this workspace: to
// show which machines a join could start with, never to join them.
func printSeen(w io.Writer, seen []node.SeenDeck) {
	if len(seen) == 0 {
		return
	}
	fmt.Fprintln(w, "\nseen on this network, not in this workspace (invite one with agentctl machines invite):")
	tw := tabwriter.NewWriter(w, 0, 2, 3, ' ', 0)
	fmt.Fprintln(tw, "  NAME\tCA\tADDRESS")
	for _, d := range seen {
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", d.Name, caBrief(d.CA), strings.Join(d.Addresses, " "))
	}
	_ = tw.Flush()
}

// caBrief is the start of a CA fingerprint, as join codes carry it
// (sha256:AB:CD:EF:01:23:45:67:89 → ABCDEF0123456789).
func caBrief(fp string) string {
	hex := strings.ReplaceAll(strings.TrimPrefix(fp, "sha256:"), ":", "")
	if len(hex) > 16 {
		hex = hex[:16]
	}
	return hex
}

// machineStatus is the STATUS column: "online · 38 ms", or the away word
// with since when ("out of reach since 10:31", or a day for older ones).
func machineStatus(st machines.State, now time.Time) string {
	if st.Reachable {
		return fmt.Sprintf("online · %d ms", st.RTTMs)
	}
	if st.AwaySince.IsZero() {
		return node.AwayWord
	}
	since := st.AwaySince.Local()
	when := since.Format("15:04")
	if now.Sub(since) > 20*time.Hour {
		when = since.Format("Jan 2 15:04")
	}
	s := node.AwayWord + " since " + when
	if st.OneWay {
		s += " (it reaches this machine; this one can't reach it: its port 7341?)"
	}
	return s
}

// answerError is ": <error>" from an answer's body, if it has one.
func answerError(body []byte) string {
	var e struct{ Error string }
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return ": " + e.Error
	}
	return ""
}

// scopeWords says what a scope lets a machine do.
func scopeWords(s string) string {
	switch s {
	case "admin":
		return "start, stop and move agents (admin)"
	case "act":
		return "answer and prompt agents (act)"
	}
	return s
}
