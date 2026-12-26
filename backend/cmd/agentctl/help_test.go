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
