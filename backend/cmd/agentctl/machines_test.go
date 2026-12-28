package main

import (
	"bytes"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// Decks seen on the LAN are listed under the machines, as decks to invite:
// name, the start of the CA fingerprint (as a join code carries it), where.
func TestPrintSeen(t *testing.T) {
	var b bytes.Buffer
	printSeen(&b, nil)
	if b.Len() != 0 {
		t.Fatalf("printed %q with nothing seen", b.String())
	}
	printSeen(&b, []node.SeenDeck{{Name: "renderer", CA: "sha256:3D:1F:9A:0C:55:E2:B7:A1:00:11", Addresses: []string{"192.0.2.7:7341"}, At: time.Now()}})
	out := b.String()
	for _, want := range []string{"seen on this network, not in this workspace", "renderer", "3D1F9A0C55E2B7A1", "192.0.2.7:7341"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// agentctl machines: this machine's CA first, then each machine with its
// agents and version, a version unlike this machine's marked.
func TestPrintMachines(t *testing.T) {
	r := machinesReply{Name: "studio", Version: "0.8.0", Fingerprint: "ab12cd",
		Machines: []local.MachineRow{
			{State: machines.State{Name: "attic", Reachable: true, Version: "0.8.0"}, Address: "192.0.2.4:7341"},
			{State: machines.State{Name: "loft", Reachable: true, Version: "0.7.2"}, Address: "192.0.2.5:7341"},
		}}
	agents := agentsPerMachine([]model.Agent{{ID: "a1"}, {ID: "a2"}, {ID: "a3", Machine: "attic"}}, "studio")
	var b bytes.Buffer
	if err := printMachines(&b, r, agents, time.Now()); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	for _, want := range []string{
		"studio · 0.8.0 · CA ab12cd\n",
		"NAME     STATUS",
		"AGENTS   VERSION",
		"studio   this machine    2        0.8.0",
		"attic    ",
		"1        0.8.0",
		"0.7.2 *",
		"* not this machine's version",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "0.8.0 *") {
		t.Errorf("the same version marked:\n%s", got)
	}
}

// A machine another one removed says who removed it and when, and how to
// come back; once it is in a workspace again the service sends no removed.
func TestPrintMachinesRemoved(t *testing.T) {
	now := time.Now()
	at := now.Add(-time.Hour)
	r := machinesReply{Name: "garage", Version: "0.8.0", Fingerprint: "ab12cd", Removed: &local.Removed{By: "attic", At: at}}
	var b bytes.Buffer
	if err := printMachines(&b, r, nil, now); err != nil {
		t.Fatal(err)
	}
	want := "attic removed this machine from the workspace at " + at.Local().Format("15:04") + "; to join again, get a new join code"
	if at.Local().Format("2006-01-02") != now.Local().Format("2006-01-02") {
		want = "attic removed this machine from the workspace at " + at.Local().Format("Jan 2 15:04") + "; to join again, get a new join code"
	}
	if got := b.String(); !strings.Contains(got, want) || !strings.Contains(got, "garage is on its own") {
		t.Errorf("no %q in:\n%s", want, got)
	}
	b.Reset()
	r.Removed = nil
	_ = printMachines(&b, r, nil, now)
	if strings.Contains(b.String(), "removed") {
		t.Errorf("a removal printed without one:\n%s", b.String())
	}
}

// A held machine gets a line naming who brought it in and both ways out;
// remove names the machines it held.
func TestPrintMachinesHeld(t *testing.T) {
	now := time.Now()
	r := machinesReply{Name: "studio", Version: "0.8.0", Machines: []local.MachineRow{
		{State: machines.State{Name: "build-2"}, Held: &node.Held{Because: "attic", Since: now.Add(-time.Minute), Scope: "admin"}},
		{State: machines.State{Name: "garage"}},
	}}
	var b bytes.Buffer
	if err := printMachines(&b, r, nil, now); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if !strings.Contains(got, "build-2 is cut off here (") || !strings.Contains(got, "attic introduced it and was removed") ||
		!strings.Contains(got, "agentctl machines confirm build-2") || !strings.Contains(got, "agentctl machines remove build-2") {
		t.Errorf("no held line for build-2:\n%s", got)
	}
	if strings.Contains(got, "garage is cut off") {
		t.Errorf("garage isn't held:\n%s", got)
	}
	if s := heldAfterRemove("attic", []string{"build-2", "loft"}); !strings.HasPrefix(s, "attic also brought in build-2, loft: cut off here") {
		t.Errorf("remove's line: %q", s)
	}
	if s := confirmedLine("build-2", false); !strings.HasPrefix(s, "build-2 is let back") {
		t.Errorf("confirm's line: %q", s)
	}
	// Revoked by hand before it was held: confirm says it stays cut off.
	if s := confirmedLine("build-2", true); !strings.Contains(s, "stays cut off") || strings.Contains(s, "let back") {
		t.Errorf("confirm's line for a revoked machine: %q", s)
	}
}

// invite prints the join line with this machine's real addresses, one per
// address; with none known it keeps the placeholder.
func TestPrintInvite(t *testing.T) {
	r := inviteReply{Name: "studio", Code: "ABCDE-FGHIJ-3D1F9A0C55E2B7A1", Port: "7341", Fingerprint: "sha256:3D:1F", Expires: time.Now().Add(5 * time.Minute),
		Addresses: []string{"192.0.2.7:7341", "studio.local:7341"}}
	var b bytes.Buffer
	printInvite(&b, r)
	out := b.String()
	for _, want := range []string{"agentctl machines join 192.0.2.7:7341 ABCDE-FGHIJ-3D1F9A0C55E2B7A1", "agentctl machines join studio.local:7341 ABCDE-FGHIJ-3D1F9A0C55E2B7A1", "CA sha256:3D:1F"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "<this machine's address>") {
		t.Errorf("a placeholder with addresses known:\n%s", out)
	}
	b.Reset()
	r.Addresses = nil
	printInvite(&b, r)
	if !strings.Contains(b.String(), "agentctl machines join <this machine's address>:7341 ABCDE") {
		t.Errorf("no placeholder line without addresses:\n%s", b.String())
	}
}

// Only addresses another machine can use: no loopback, no link-local
// (169.254.x.x, fe80::), no IPv6.
func TestUsableIPs(t *testing.T) {
	addr := func(s string) net.Addr {
		_, n, _ := net.ParseCIDR(s)
		n.IP = net.ParseIP(strings.Split(s, "/")[0])
		return n
	}
	got := usableIPs([]net.Addr{addr("127.0.0.1/8"), addr("192.0.2.4/24"), addr("169.254.10.3/16"), addr("fe80::1/64"), addr("2001:db8::4/64"), addr("198.51.100.7/24")})
	if strings.Join(got, " ") != "192.0.2.4 198.51.100.7" {
		t.Errorf("got %v", got)
	}
}

// A disputed name shows both CAs it was offered with, the one held here and
// the one refused (once, however many sent it), and how to tell the real one.
func TestPrintDisputeShowsBothCAs(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	note := node.MemberNote{Disputed: &at, Conflicts: []node.Conflict{
		{By: "attic", CAFingerprint: "sha256:BB:02", At: at},
		{By: "loft", CAFingerprint: "sha256:BB:02", At: at},
	}}
	var b bytes.Buffer
	printNote(&b, "renderer", "sha256:AA:01", note)
	out := b.String()
	for _, want := range []string{
		"renderer was offered with two CAs",
		"CA sha256:AA:01  in the record held here",
		"CA sha256:BB:02  sent by attic",
		"run agentctl machines on renderer: its first line shows its CA",
		"agentctl machines resolve renderer --ca <that fingerprint>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "  CA sha256:BB:02") != 1 {
		t.Errorf("the refused CA shown more than once:\n%s", out)
	}
}

// leave and remove take --yes anywhere among their words; without it and
// without a terminal to ask on, they stop and say how to go on.
func TestLeaveAndRemoveAskFirst(t *testing.T) {
	rest, yes := withYes([]string{"--yes", "renderer"})
	if !yes || len(rest) != 1 || rest[0] != "renderer" {
		t.Fatalf("withYes = %q, %v", rest, yes)
	}
	if _, yes := withYes([]string{"renderer"}); yes {
		t.Fatal("yes without --yes")
	}
	if err := askFirst(true, "?", "not left"); err != nil {
		t.Fatalf("--yes still asked: %v", err)
	}
	if stdinIsTerminal() {
		t.Skip("stdin is a terminal")
	}
	err := askFirst(false, "?", "not left")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("no terminal, no --yes: %v", err)
	}
}

// A name disputed and then joined by code is a machine row that is still
// disputed: it shows the CA it is linked with and the other one.
func TestPrintLinkedDisputeShowsBothCAs(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	r := machinesReply{Name: "studio", Version: "0.8.0", Fingerprint: "ab12cd",
		Machines: []local.MachineRow{{State: machines.State{Name: "renderer", Reachable: true}, CAFingerprint: "sha256:AA:01",
			MemberNote: node.MemberNote{Disputed: &at, Conflicts: []node.Conflict{{By: "loft", CAFingerprint: "sha256:BB:02", At: at}}}}}}
	var b bytes.Buffer
	if err := printMachines(&b, r, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"CA sha256:AA:01  in the record held here", "CA sha256:BB:02  sent by loft"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// leave asks what it will do: leave a workspace, or, linked with no machine,
// only cancel the introductions under way; with neither it doesn't ask.
func TestLeaveQuestion(t *testing.T) {
	if _, ok := leaveQuestion(machinesReply{}); ok {
		t.Fatal("asked with nothing to leave")
	}
	q, ok := leaveQuestion(machinesReply{Members: []local.MemberRow{{Name: "loft", State: "joining"}}})
	if !ok || !strings.Contains(q, "cancels the introductions with loft") || strings.Contains(q, "member list") || !strings.Contains(q, "stay as they are") {
		t.Fatalf("introductions only: %q %v", q, ok)
	}
	// A member it never linked with (an introduction that ran out, its only
	// link removed): leave still runs, and forgets the list.
	q, ok = leaveQuestion(machinesReply{Members: []local.MemberRow{{Name: "garage", State: "member"}}})
	if !ok || !strings.Contains(q, "forgets the member list (garage)") || strings.Contains(q, "introductions") || !strings.Contains(q, "stay as they are") {
		t.Fatalf("a member only listed: %q %v", q, ok)
	}
	q, ok = leaveQuestion(machinesReply{Members: []local.MemberRow{{Name: "loft", State: "expected"}, {Name: "garage", State: "member"}}})
	if !ok || !strings.Contains(q, "cancels the introductions with loft and forgets the member list (garage)") {
		t.Fatalf("both: %q %v", q, ok)
	}
	// Removed and on its own: leave forgets who removed it.
	q, ok = leaveQuestion(machinesReply{Removed: &local.Removed{By: "attic"}})
	if !ok || !strings.Contains(q, "forgets that attic removed this machine") {
		t.Fatalf("removed: %q %v", q, ok)
	}
	q, ok = leaveQuestion(machinesReply{Machines: []local.MachineRow{{State: machines.State{Name: "attic"}}}})
	if !ok || !strings.Contains(q, "start empty again") {
		t.Fatalf("in a workspace: %q %v", q, ok)
	}
}
