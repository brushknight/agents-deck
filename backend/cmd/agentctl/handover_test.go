package main

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// agentctl handover takes its flags before or after the agent, in any
// order, as the usage line shows them.
func TestHandoverFlagsInAnyOrder(t *testing.T) {
	want := handoverArgs{agent: "k3f9a2@a", folder: "/work/shop", account: "work", yes: true}
	for _, args := range [][]string{
		{"k3f9a2@a", "--folder", "/work/shop", "--account", "work", "--yes"},
		{"--folder", "/work/shop", "--yes", "--account", "work", "k3f9a2@a"},
		{"--yes", "k3f9a2@a", "--folder", "/work/shop", "--account", "work"},
		{"--folder=/work/shop", "k3f9a2@a", "-account", "work", "-yes"},
		{"-folder", "/work/shop", "--account=work", "--yes", "k3f9a2@a"},
	} {
		got, err := parseHandover(args)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v", args, got, err)
		}
	}
	if got, err := parseHandover([]string{"--force", "k3f9a2@a"}); err != nil || !got.force || got.yes || got.agent != "k3f9a2@a" {
		t.Errorf("--force: %+v %v", got, err)
	}
	for _, args := range [][]string{{}, {"--yes"}, {"a@b", "c@d"}, {"a@b", "--folder"}, {"a@b", "--nope"}} {
		if _, err := parseHandover(args); err == nil || !strings.Contains(err.Error(), "usage: agentctl handover") {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// The plan says the folder here, the conversation's size and where its
// work stands, and lists every refusal.
func TestHandoverPlanText(t *testing.T) {
	p := plannedMove{From: "attic", Folder: "/work/shop", Files: 1191, Bytes: 863 << 20, Estimate: 120 << 20, Free: 40 << 30,
		Work: handover.Work{Branch: "feature/x", Commit: strings.Repeat("a", 40)}}
	got := p.text("k3f9a2@a", "/w/shop", "attic")
	for _, s := range []string{"would move here", "/work/shop", "1191 files, 863 MB (about 120 MB to send)", "40 GB",
		"feature/x at aaaaaaa, pushed"} {
		if !strings.Contains(got, s) {
			t.Errorf("no %q in:\n%s", s, got)
		}
	}
	if strings.Contains(got, "can't move") {
		t.Errorf("a refusal in a clean plan:\n%s", got)
	}
	p.Refused = []string{"the conversation is 5 GB in 1191 files, and a handover carries at most 4 GB and 20000 files", "not enough free disk\x1b[2J"}
	got = p.text("k3f9a2@a", "/w/shop", "attic")
	if !strings.Contains(got, "It can't move:\n  - the conversation is 5 GB") || strings.Contains(got, "\x1b") {
		t.Errorf("refusals:\n%q", got)
	}
}

// agentctl machines start-on --help is start-on's own help.
func TestMachinesSubcommandHelp(t *testing.T) {
	h := helpForArgs("machines", []string{"start-on", "--help"})
	if !strings.Contains(h, "agentctl machines start-on --confirm") || !strings.Contains(h, "trust them on this machine") ||
		strings.Contains(h, "view-password") || strings.Contains(h, "invite") {
		t.Errorf("start-on:\n%s", h)
	}
	if helpForArgs("machine", []string{"start-on"}) != h {
		t.Error("the alias machine")
	}
	if helpForArgs("machines", []string{"--help"}) != helpFor("machines") {
		t.Error("machines --help isn't the machines help")
	}
	if helpForArgs("machines", []string{"nope", "--help"}) != helpFor("machines") {
		t.Error("an unknown subcommand's help isn't the machines help")
	}
}
