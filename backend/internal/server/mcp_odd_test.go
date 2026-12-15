package server

import (
	"strings"
	"testing"
)

// An id with a "?" or a "%" in it gets the words the API gave it before
// tools went on the bus: the tool escaped the id into the path, so the
// route it read as was the path as built. "a1?" and "a%2Fb" are ids no agent
// has (the service's answer, as for any unknown id); "a%zz" too, never "bad
// path"; "a1/interrupt?" reads as a longer route, which needs admin.
func TestMCPOddIDWordsAsTheAPIGaveThem(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.LocalAddr = "127.0.0.1:7340"
	h := s.LocalHandler()
	words := func(id string) string {
		_, out := rpc(h, "/mcp", tok["doer"], call("send_prompt", map[string]any{"agent_id": id, "text": "made-up task", "mode": "now"}))
		text, isErr := toolText(t, out)
		if !isErr {
			t.Fatalf("%q went through: %s", id, text)
		}
		return text
	}
	unknown := words("zz9")
	for _, id := range []string{"a1?", "a%2Fb", "a%zz", "a1#"} {
		if got, want := words(id), strings.ReplaceAll(unknown, "zz9", id); got != want {
			t.Errorf("%q: %q, want %q", id, got, want)
		}
	}
	if got := words("a1/interrupt?"); got != "mcp:doer may act, this needs admin: create a token with a wider scope in Settings, MCP" {
		t.Errorf("a1/interrupt?: %q", got)
	}
	lines := auditLines(t, s)
	if l := lines[len(lines)-1]; l.Action != "POST /v1/agents/a1/interrupt?/prompt" || l.Status != 403 || l.Detail != "refused: act, needs admin" {
		t.Errorf("line: %+v", l)
	}
}
