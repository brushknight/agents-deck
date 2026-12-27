package main

import (
	"strings"
	"testing"
)

// The help opens with the Agents group: starting, restarting, bringing back
// and moving an agent come first, so restart is easy to find. Each command
// is written out once.
func TestHelpAgentsFirst(t *testing.T) {
	groups := strings.SplitN(usage, "\nEverything else\n", 2)
	if len(groups) != 2 {
		t.Fatal("the help has no \"Everything else\" group after Agents")
	}
	agents, rest := groups[0], groups[1]
	if !strings.Contains(agents, "\nAgents\n") {
		t.Fatal("the help doesn't open with an Agents group")
	}
	for _, cmd := range []string{"new", "restart", "resume", "restore", "handoff"} {
		if !strings.Contains(agents, "  agentctl "+cmd+" ") {
			t.Errorf("agentctl %s is not in the Agents group", cmd)
		}
		if strings.Contains(rest, "  agentctl "+cmd+" ") {
			t.Errorf("agentctl %s is written out again after the Agents group", cmd)
		}
	}
}

// handover and handoff differ by two letters: each one's help names the
// other, and so does each one's error when the agent isn't found.
func TestHandoverAndHandoffNameEachOther(t *testing.T) {
	entry := func(cmd string) string {
		i := strings.Index(usage, "  agentctl "+cmd+" ")
		if i < 0 {
			t.Fatalf("agentctl %s is not in the help", cmd)
		}
		rest := usage[i+2:]
		if j := strings.Index(rest, "\n  agentctl "); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	if !strings.Contains(entry("handover"), "handoff") {
		t.Error("the handover help doesn't name handoff")
	}
	if !strings.Contains(entry("handoff"), "handover") {
		t.Error("the handoff help doesn't name handover")
	}
	if !strings.Contains(handoverNotHandoff, "agentctl handoff") || !strings.Contains(handoffNotHandover, "agentctl handover") {
		t.Error("the not-found hints don't name the other command")
	}
}

// The machines line of the help lists every subcommand of agentctl machines.
func TestHelpListsEveryMachinesCommand(t *testing.T) {
	i := strings.Index(usage, "  agentctl machines ")
	if i < 0 {
		t.Fatal("agentctl machines is not in the help")
	}
	line := usage[i:]
	line = line[:strings.Index(line, "\n                                 ")]
	for _, sub := range []string{"invite", "join", "remove", "resolve", "leave", "waiting", "cancel", "start-on"} {
		if !strings.Contains(line, sub) {
			t.Errorf("the help's machines line leaves out %s:\n%s", sub, line)
		}
	}
}
