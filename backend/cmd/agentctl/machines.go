package main

// agentctl machines: the other machines of a multi-node workspace.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

const machinesUsage = `usage: agentctl machines                      the machines of this workspace
       agentctl machines invite               a one-time code for a new machine (5 minutes)
       agentctl machines join <address> <code>  join the workspace of the machine at address
       agentctl machines remove <name> [--yes]  take a machine out of the workspace, on every member (asks first)
       agentctl machines confirm <name>       let back a machine held since the machine that introduced it was removed
       agentctl machines resolve <name> --ca <fingerprint>  keep that CA for a name offered with two, drop the other
       agentctl machines leave [--yes]        take this machine out of the workspace (every member is told; asks first)
       agentctl machines waiting              calls waiting for a machine out of reach, and recent answers
       agentctl machines cancel <key>         take a waiting call back before it goes
       agentctl machines start-on [<machine> | here]
                                              where new agents of a project start (with a folder
                                              there); here: the machine you start them from
       agentctl machines start-on --tag <tag> <machine> | none
                                              agents of projects with the tag start on the machine
       agentctl machines start-on --confirm   show the rules and trust them on this machine as
                                              shown: until then a rule this machine didn't set
                                              never moves a start of a project with a folder here
       agentctl machines start-on --drop <rule>
                                              remove one rule (startOn or startByTag/<tag>), as shown
       agentctl machines view-password [status]
                                              can the other machines view this one, and since when
       agentctl machines view-password set [--generate]
                                              set or change this machine's view password: the other
                                              machines ask for it before they show this machine's
                                              dashboard. Asked twice, never shown; --generate makes
                                              one and prints it once. Changing one that is set asks
                                              for the current one first
       agentctl machines view-password clear [--yes]
                                              turn viewing off: no machine can view this one. Asks
                                              for the current password
       agentctl machines view-password reset [--generate] [--yes]
                                              forgot it: set a new one without the current one. Every
                                              open view ends, locked-out machines stay locked out,
                                              and agentctl doctor says so for a day
       agentctl machines views                which machines view this one now, and which are
                                              locked out after wrong passwords
       agentctl machines views end [<name>]   end a machine's view of this one, or every view`

func machinesCmd(args []string) error {
	if len(args) == 0 {
		return machinesList()
	}
	switch args[0] {
	case "invite":
		var r inviteReply
		if err := call("POST", "/local/machines/invite", nil, &r); err != nil {
			return err
		}
		printInvite(os.Stdout, r)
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
	case "confirm":
		if len(args) != 2 {
			return errors.New(machinesUsage)
		}
		var r struct{ Revoked bool }
		if err := call("POST", "/local/machines/confirm", map[string]string{"name": args[1]}, &r); err != nil {
			return err
		}
		fmt.Print(confirmedLine(args[1], r.Revoked))
		return nil
	case "resolve":
		if len(args) != 4 || args[2] != "--ca" {
			return errors.New(machinesUsage)
		}
		if err := call("POST", "/local/machines/resolve", map[string]string{"name": args[1], "ca": args[3]}, nil); err != nil {
			return err
		}
		fmt.Printf("%s keeps CA %s here; records with the other CA are dropped\n", args[1], args[3])
		return nil
	case "remove", "rm":
		rest, yes := withYes(args[1:])
		if len(rest) != 1 {
			return errors.New(machinesUsage)
		}
		args = []string{args[0], rest[0]}
		if err := askFirst(yes, fmt.Sprintf("Remove %s from the workspace? Every member stops letting it in, and it leaves when it is told. [y/N] ", args[1]), "not removed"); err != nil {
			return err
		}
		var r struct {
			Name string
			Told bool
			Held []string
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
		if len(r.Held) > 0 {
			fmt.Print(heldAfterRemove(r.Name, r.Held))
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
	case "start-on":
		return startOnCmd(args[1:])
	case "view-password":
		return viewPasswordCmd(args[1:])
	case "views":
		return viewsCmd(args[1:])
	case "leave":
		rest, yes := withYes(args[1:])
		if len(rest) != 0 {
			return errors.New(machinesUsage)
		}
		var now machinesReply
		if err := call("GET", "/local/machines", nil, &now); err != nil {
			return err
		}
		q, ok := leaveQuestion(now)
		if !ok {
			fmt.Println("this machine isn't in a workspace")
			return nil
		}
		if err := askFirst(yes, q, "not left"); err != nil {
			return err
		}
		var r struct{ Left, Cancelled []string }
		if err := callTimeout("POST", "/local/machines/leave", nil, &r, 60*time.Second); err != nil {
			return err
		}
		switch {
		case len(r.Left) > 0:
			fmt.Printf("left the workspace: %s\n", strings.Join(r.Left, ", "))
		case len(r.Cancelled) > 0:
			fmt.Printf("cancelled the introductions with %s; nothing shared was emptied\n", strings.Join(r.Cancelled, ", "))
		case len(now.Members) > 0:
			fmt.Println("forgot the member list; nothing shared was emptied")
		case now.Removed != nil:
			fmt.Printf("forgot that %s removed this machine\n", now.Removed.By)
		default:
			fmt.Println("this machine isn't in a workspace")
		}
		return nil
	}
	return errors.New(machinesUsage)
}

// inviteReply is POST /local/machines/invite's answer.
type inviteReply struct {
	Name, Code, Port, Fingerprint string
	Expires                       time.Time
	Addresses                     []string // where the new machine can reach this one
}

// printInvite prints the code and the line to run on the new machine: one
// line per address this machine is reached on, or a placeholder when it
// knows none.
func printInvite(w io.Writer, r inviteReply) {
	fmt.Fprintf(w, "join code: %s (one use, until %s)\n", r.Code, r.Expires.Local().Format("15:04"))
	if len(r.Addresses) == 0 {
		fmt.Fprintf(w, "on the new machine:\n  agentctl machines join <this machine's address>:%s %s\n", r.Port, r.Code)
	} else {
		fmt.Fprintf(w, "on the new machine, with the first address it can reach:\n")
		for _, a := range r.Addresses {
			fmt.Fprintf(w, "  agentctl machines join %s %s\n", a, r.Code)
		}
	}
	fmt.Fprintf(w, "this machine: %s · CA %s\n", r.Name, r.Fingerprint)
}

func machinesList() error {
	var r machinesReply
	if err := call("GET", "/local/machines", nil, &r); err != nil {
		return err
	}
	var agents map[string]int
	if s, err := state(); err == nil {
		agents = agentsPerMachine(s.Agents, r.Name)
	}
	return printMachines(os.Stdout, r, agents, time.Now())
}

// machinesReply is GET /local/machines's answer.
type machinesReply struct {
	Name        string
	Version     string // this machine's
	Fingerprint string // this machine's CA
	Machines    []local.MachineRow
	Members     []local.MemberRow
	Seen        []node.SeenDeck
	// ViewPassword: whether the other machines can view this one.
	ViewPassword *viewsvc.Status
	Removed      *local.Removed // who removed this machine, and when
}

// leaveQuestion is what leave asks, from agentctl machines as it is now; ok
// false when there is nothing to leave. Linked with no machine, leaving
// only cancels the introductions under way and forgets the member list
// (members it never linked with: an introduction that ran out, its only
// link removed): the shared feed is left as it is, and the question says so.
func leaveQuestion(r machinesReply) (q string, ok bool) {
	if len(r.Machines) > 0 {
		return "Leave the workspace? Every member is told and forgets this machine; projects, links and the map here start empty again. [y/N] ", true
	}
	under, listed := loneMembers(r)
	var does []string
	if len(under) > 0 {
		does = append(does, "cancels the introductions with "+strings.Join(under, ", "))
	}
	if len(listed) > 0 {
		does = append(does, "forgets the member list ("+strings.Join(listed, ", ")+")")
	}
	if r.Removed != nil {
		does = append(does, "forgets that "+r.Removed.By+" removed this machine")
	}
	if len(does) == 0 {
		return "", false
	}
	return fmt.Sprintf("This machine isn't linked with another machine yet. Leaving %s; projects, links and the map here stay as they are. [y/N] ", strings.Join(does, " and ")), true
}

// loneMembers splits the member list of a machine linked with none:
// introductions under way, and members it only lists.
func loneMembers(r machinesReply) (under, listed []string) {
	for _, m := range r.Members {
		if m.State == "joining" || m.State == "expected" {
			under = append(under, m.Name)
		} else {
			listed = append(listed, m.Name)
		}
	}
	return under, listed
}

// withYes takes --yes (or -y) out of args.
func withYes(args []string) (rest []string, yes bool) {
	for _, a := range args {
		if a == "--yes" || a == "-yes" || a == "-y" {
			yes = true
			continue
		}
		rest = append(rest, a)
	}
	return rest, yes
}

// askFirst asks q on the terminal unless yes; no answer, or no terminal to
// ask on, stops with no (a script passes --yes).
func askFirst(yes bool, q, no string) error {
	if yes {
		return nil
	}
	if !stdinIsTerminal() {
		return errors.New(no + ": confirm with --yes")
	}
	if !confirm(q, false) {
		return errors.New(no)
	}
	return nil
}

// agentsPerMachine counts the agents on each machine, by its name: an
// agent without a machine runs on this one (self).
func agentsPerMachine(agents []model.Agent, self string) map[string]int {
	out := map[string]int{}
	for _, a := range agents {
		m := a.Machine
		if m == "" {
			m = self
		}
		out[m]++
	}
	return out
}

// printMachines prints agentctl machines: this machine and its CA first,
// then every machine with its status, agents, version (marked when it
// isn't this machine's), waiting calls and address, then the members not
// linked yet, the notes, and the decks seen on the LAN.
func printMachines(w io.Writer, r machinesReply, agents map[string]int, now time.Time) error {
	w = printableWriter{w} // names, versions and addresses come from other machines
	if r.Fingerprint != "" {
		fmt.Fprintf(w, "%s · %s · CA %s\n", r.Name, r.Version, r.Fingerprint)
	}
	if r.Removed != nil && len(r.Machines) == 0 {
		fmt.Fprintf(w, "%s; %s\n", diagsvc.RemovedLine(r.Removed.By, r.Removed.At, now), diagsvc.RemovedHint)
	}
	if len(r.Machines) == 0 && len(r.Members) == 0 {
		fmt.Fprintf(w, "%s is on its own: agentctl machines invite makes a code for another machine\n", r.Name)
		printSeen(w, r.Seen)
		return nil
	}
	defer printSeen(w, r.Seen)
	count := func(name string) string {
		if n := agents[name]; n > 0 {
			return fmt.Sprint(n)
		}
		return ""
	}
	differs := false
	tw := tabwriter.NewWriter(w, 0, 2, 3, ' ', 0)
	fmt.Fprintln(tw, "\nNAME\tSTATUS\tAGENTS\tVERSION\tWAITING\tADDRESS")
	fmt.Fprintf(tw, "%s\tthis machine\t%s\t%s\t\t\n", r.Name, count(r.Name), r.Version)
	for _, m := range r.Machines {
		waiting := ""
		if m.Waiting > 0 {
			waiting = fmt.Sprint(m.Waiting)
		}
		version := m.Version
		if version != "" && r.Version != "" && version != r.Version {
			version += " *"
			differs = true
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", m.Name, machineStatus(m.State, now), count(m.Name), version, waiting, m.Address)
	}
	for _, m := range r.Members {
		fmt.Fprintf(tw, "%s\t%s\t\t\t\t\n", m.Name, memberStatus(m))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if differs {
		fmt.Fprintln(w, "* not this machine's version: machines on different versions may not take each other's shared changes; agentctl doctor says when they don't")
	}
	for _, m := range r.Machines {
		if m.Held != nil {
			fmt.Fprintf(w, "%s is cut off here (%s): %s introduced it and was removed. If %s is yours: agentctl machines confirm %s; if not: agentctl machines remove %s\n",
				m.Name, noteWhen(m.Held.Since), m.Held.Because, m.Name, m.Name, m.Name)
		}
		printNote(w, m.Name, m.CAFingerprint, m.MemberNote) // linked, and still disputed after a code join
	}
	for _, m := range r.Members {
		printNote(w, m.Name, m.CAFingerprint, m.MemberNote)
	}
	return nil
}

// heldAfterRemove is what remove says about the machines the removed one
// had introduced here: cut off until confirmed.
func heldAfterRemove(removed string, held []string) string {
	return fmt.Sprintf("%s also brought in %s: cut off here until you say it stays (agentctl machines confirm <name>), or take it out (agentctl machines remove <name>)\n",
		removed, strings.Join(held, ", "))
}

// confirmedLine is what agentctl machines confirm says. revoked: the
// machine was revoked here by hand before it was held, and stays so.
func confirmedLine(name string, revoked bool) string {
	if revoked {
		return fmt.Sprintf("%s is no longer held, but it stays cut off: it was revoked here (agentctl devices revoke) before it was held, and confirming doesn't undo that. To link it again: agentctl machines remove %s, then join it again with a new code\n", name, name)
	}
	return fmt.Sprintf("%s is let back: linked with this machine again, with the scope it had, on this machine's word from now on\n", name)
}

// printNote prints what this machine noted about a member's CA: it came
// back with another one after it was removed, or records naming another
// one were refused. held is the CA in the record this machine holds for it.
func printNote(w io.Writer, name, held string, n node.MemberNote) {
	for _, r := range n.Returned {
		fmt.Fprintf(w, "%s came back with another CA, introduced by %s (%s)\n", name, r.By, noteWhen(r.At))
	}
	if n.Disputed != nil {
		fmt.Fprintf(w, "%s was offered with two CAs (%s): the shared feed leaves out what is written in its name until an admin here keeps one\n", name, noteWhen(*n.Disputed))
		if held != "" {
			fmt.Fprintf(w, "  CA %s  in the record held here\n", held)
		}
		shown := map[string]bool{held: true}
		for _, c := range n.Conflicts {
			if !shown[c.CAFingerprint] {
				shown[c.CAFingerprint] = true
				fmt.Fprintf(w, "  CA %s  sent by %s\n", c.CAFingerprint, c.By)
			}
		}
		fmt.Fprintf(w, "  to tell the real one, run agentctl machines on %s: its first line shows its CA; then agentctl machines resolve %s --ca <that fingerprint>\n", name, name)
	}
	for _, c := range n.Conflicts {
		fmt.Fprintf(w, "%s: %s sent a record with another CA for it (%s), refused (%s)\n", name, c.By, c.CAFingerprint, noteWhen(c.At))
	}
}

// noteWhen is a note's time, local, with the day when it isn't today.
func noteWhen(t time.Time) string {
	t = t.Local()
	if t.Format("2006-01-02") != time.Now().Format("2006-01-02") {
		return t.Format("Jan 2 15:04")
	}
	return t.Format("15:04")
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

// startOnCmd is agentctl machines start-on: the workspace's rules for
// where new agents of a project start (PATCH /admin/v1/settings startOn,
// startByTag); with no rule given, it shows them.
func startOnCmd(args []string) error {
	var set map[string]any
	switch {
	case len(args) == 0:
	case len(args) == 1 && (args[0] == "--confirm" || args[0] == "-confirm"):
		return confirmStartRules()
	case len(args) == 2 && (args[0] == "--drop" || args[0] == "-drop"):
		return dropStartRule(args[1])
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		m := args[0]
		if m == "here" {
			m = ""
		}
		set = map[string]any{"startOn": m}
	case len(args) == 3 && (args[0] == "--tag" || args[0] == "-tag"):
		m := args[2]
		if m == "none" {
			m = ""
		}
		set = map[string]any{"startByTag": map[string]string{args[1]: m}}
	default:
		return errors.New(machinesUsage)
	}
	var st startRules
	if set != nil {
		var res struct{ Settings json.RawMessage }
		if err := adminCall("PATCH", "/admin/v1/settings", set, &res); err != nil {
			return err
		}
		if json.Unmarshal(res.Settings, &st) != nil {
			if err := adminCall("GET", "/admin/v1/settings", nil, &st); err != nil {
				return err
			}
		}
	} else if err := adminCall("GET", "/admin/v1/settings", nil, &st); err != nil {
		return err
	}
	st.print(time.Now())
	return nil
}

// startRules is the placement part of GET /admin/v1/settings.
type startRules struct {
	StartOn    string
	StartByTag map[string]string
	StartRules []struct {
		Rule, Tag, Machine, By string
		At                     int64
		Stamp                  json.RawMessage
		Confirmed              bool
		Unknown                bool
	}
}

// dropStartRule is agentctl machines start-on --drop <rule>: it shows the
// rule, then removes it as shown (its stamp); one written again in
// between is skipped, and said so.
func dropStartRule(rule string) error {
	var st startRules
	if err := adminCall("GET", "/admin/v1/settings", nil, &st); err != nil {
		return err
	}
	var want []map[string]any
	for _, r := range st.StartRules {
		if r.Rule == rule && len(r.Stamp) > 0 {
			who := ""
			if r.By != "" {
				who = ", written as " + printable(r.By)
			}
			fmt.Printf("removing %s: it sends agents to %s%s\n", printable(r.Rule), printable(r.Machine), who)
			want = append(want, map[string]any{"rule": r.Rule, "stamp": r.Stamp})
		}
	}
	if len(want) == 0 {
		return fmt.Errorf("no rule %s: agentctl machines start-on lists them (startOn, startByTag/<tag>)", printable(rule))
	}
	var res struct {
		Dropped     []string
		DropSkipped []struct{ Rule, Why string }
	}
	if err := adminCall("PATCH", "/admin/v1/settings", map[string]any{"dropStartRules": want}, &res); err != nil {
		return err
	}
	for _, r := range res.Dropped {
		fmt.Printf("removed %s, on every machine of the workspace\n", printable(r))
	}
	for _, r := range res.DropSkipped {
		fmt.Printf("skipped %s: %s\n", printable(r.Rule), printable(r.Why))
	}
	return nil
}

// confirmStartRules is agentctl machines start-on --confirm: it shows the
// rules, then trusts on this machine exactly the ones it showed that
// weren't trusted yet, each as shown (its stamp); one written again in
// between is skipped, and said so.
func confirmStartRules() error {
	var st startRules
	if err := adminCall("GET", "/admin/v1/settings", nil, &st); err != nil {
		return err
	}
	st.print(time.Now())
	var want []map[string]any
	for _, r := range st.StartRules {
		if !r.Confirmed && r.Rule != "" && len(r.Stamp) > 0 {
			want = append(want, map[string]any{"rule": r.Rule, "stamp": r.Stamp})
		}
	}
	if len(want) == 0 {
		fmt.Println("nothing to confirm: this machine trusts every rule above")
		return nil
	}
	var res struct {
		Confirmed []string
		Skipped   []struct{ Rule, Why string }
	}
	if err := adminCall("PATCH", "/admin/v1/settings", map[string]any{"confirmStartRules": want}, &res); err != nil {
		return err
	}
	for _, r := range res.Confirmed {
		fmt.Printf("confirmed %s: it may now move starts of projects with a folder here\n", printable(r))
	}
	for _, r := range res.Skipped {
		fmt.Printf("skipped %s: %s\n", printable(r.Rule), printable(r.Why))
	}
	return nil
}

// print shows the rules, each with who set it and when, and the ones
// that hold nothing: not confirmed here, or for a machine the workspace
// doesn't have. Names come from other machines, so they are printed
// clean.
func (st startRules) print(now time.Time) {
	unconfirmed := 0
	unknowns := 0
	note := func(machine, by string, at int64, confirmed, unknown bool) string {
		var parts []string
		if by != "" {
			w := "written as " + printable(by) // what the shared feed says; not proof
			if at > 0 {
				t := time.UnixMilli(at).Local()
				layout := "15:04"
				if y, m, d := t.Date(); y != now.Year() || m != now.Month() || d != now.Day() {
					layout = "2 Jan 15:04"
				}
				w += " at " + t.Format(layout)
			}
			parts = append(parts, w)
		}
		if confirmed {
			parts = append(parts, "trusted here")
		} else {
			unconfirmed++
			parts = append(parts, "not confirmed here: never moves a start of a project with a folder on this machine")
		}
		if unknown {
			unknowns++
			parts = append(parts, printable(machine)+" is not known to this machine: this rule never matches here")
		}
		if len(parts) == 0 {
			return ""
		}
		return " (" + strings.Join(parts, "; ") + ")"
	}
	shown := false
	for _, r := range st.StartRules {
		if r.Tag == "" {
			fmt.Printf("new agents of a project start on %s, when it has a folder of the project%s\n", printable(r.Machine), note(r.Machine, r.By, r.At, r.Confirmed, r.Unknown))
			shown = true
		}
	}
	if !shown {
		if st.StartOn == "" {
			fmt.Println("new agents of a project start on the machine you start them from, when it has a folder of the project")
		} else { // an older service: no startRules
			fmt.Printf("new agents of a project start on %s, when it has a folder of the project\n", printable(st.StartOn))
		}
	}
	if len(st.StartRules) > 0 {
		for _, r := range st.StartRules {
			if r.Tag != "" {
				fmt.Printf("projects tagged %s start on %s%s\n", printable(r.Tag), printable(r.Machine), note(r.Machine, r.By, r.At, r.Confirmed, r.Unknown))
			}
		}
	} else {
		tags := make([]string, 0, len(st.StartByTag))
		for t := range st.StartByTag {
			tags = append(tags, t)
		}
		slices.Sort(tags)
		for _, t := range tags {
			fmt.Printf("projects tagged %s start on %s\n", printable(t), printable(st.StartByTag[t]))
		}
	}
	fmt.Println("otherwise: the machine with a folder of the project and the fewest agents running")
	if unconfirmed > 0 {
		fmt.Println("agentctl machines start-on --confirm trusts these rules on this machine, as shown above")
	}
	if unknowns > 0 {
		fmt.Println("agentctl machines start-on --drop <rule> removes a rule you no longer want, on every machine")
	}
}
