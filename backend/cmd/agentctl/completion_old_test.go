package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// A shell started before an update keeps the completion script it loaded
// then, and calls the new agentctl with it. The older script reads
// "value:description" lines; Tab must still insert the value alone, not the
// whole line with its tabs.
func TestCompletionFromAnOlderScript(t *testing.T) {
	env := demoDeck(t)
	old, _ := filepath.Abs("testdata/completion-before-tsv.zsh")
	got := complete(t, append(env, "AGENTCTL_COMPLETION_SCRIPT="+old),
		"agentctl attach infra-n", // 0: one agent
		"agentctl rm check",       // 1: another command, the same list
	)
	if c := got[0]; c.buf != "agentctl attach infra-network " {
		t.Errorf("attach infra-n: %q", c.buf)
	}
	if c := got[1]; c.buf != "agentctl rm checkout-api " {
		t.Errorf("rm check: %q", c.buf)
	}
	for _, c := range got {
		if strings.ContainsAny(c.buf, "\t$") || strings.Contains(c.buf, "--") {
			t.Errorf("a whole line was inserted: %q", c.buf)
		}
	}
}

func TestDescribeLines(t *testing.T) {
	var b strings.Builder
	compLine(&b, "Blue Heron", "Blue Heron    q7m2xd    -- idle · active 2h ago · ~/src/heron", false)
	compLine(&b, "q7m2xd", "", true)
	compLine(&b, "api:v2", "api:v2  -- running", false)
	var out strings.Builder
	describeLines(&out, b.String())
	want := "Blue Heron:q7m2xd    -- idle · active 2h ago · ~/src/heron\n" + `api\:v2:running` + "\n"
	if out.String() != want {
		t.Errorf("got\n%q\nwant\n%q", out.String(), want)
	}
}
