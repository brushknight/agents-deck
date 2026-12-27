package server

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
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

// A tool call for another machine's agent while that machine is out of
// reach waits in this machine's outbox when the away rule lets it: the
// tool says so, and never that it was done. The rest are refused.
func TestMCPToolSaysACallWaits(t *testing.T) {
	a, _, ra, rb, ctl := actPair(t)
	a.s.Tokens = &devices.Tokens{Path: filepath.Join(a.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	chief, _, err := a.s.Tokens.Create("chief", access.Admin)
	if err != nil {
		t.Fatal(err)
	}
	a.s.LocalAddr = "127.0.0.1:7340"
	h := a.s.LocalHandler()
	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+2*time.Second, func() bool { return !reachable(a, "attic") })
	// The away rule: a queued prompt and a queue cancel wait; an
	// interrupt, a prompt for now and an answer are refused, with the
	// API's words.
	for i, c := range []struct {
		tool string
		args map[string]any
	}{
		{"send_prompt", map[string]any{"agent_id": "k3f9a2@a", "text": "later", "mode": "queue"}},
		{"cancel_queued", map[string]any{"agent_id": "k3f9a2@a", "queue_id": "qza1ynl"}},
	} {
		_, out := rpc(h, "/mcp", chief, call(c.tool, c.args))
		text, isErr := toolText(t, out)
		want := "waiting: attic is out of reach, so this call for k3f9a2@a waits in line (position " + itoa(i+1) + ") and goes when attic is back, if that is within 24 h"
		if isErr || !strings.HasPrefix(text, want) || !strings.Contains(text, "agentctl machines cancel ") {
			t.Errorf("%s: %s", c.tool, text)
		}
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"interrupt", map[string]any{"agent_id": "k3f9a2@a"}, "so the interrupt was not sent. Try again once attic is back"},
		{"send_prompt", map[string]any{"agent_id": "k3f9a2@a", "text": "later", "mode": "now"}, "so the prompt was not sent. Queue it instead (mode queue)"},
		{"answer", map[string]any{"agent_id": "k3f9a2@a", "prompt_id": "p1", "key": "2"}, "so the answer was not sent. Answer again once attic is back"},
	} {
		_, out := rpc(h, "/mcp", chief, call(c.tool, c.args))
		text, isErr := toolText(t, out)
		if !isErr || !strings.HasPrefix(text, "attic is out of reach since ") || !strings.Contains(text, c.want) {
			t.Errorf("%s: %s", c.tool, text)
		}
	}
	if answers, prompts, in := ctl.seen(); len(answers)+len(prompts)+in != 0 {
		t.Errorf("ran while apart: %v %v %d", answers, prompts, in)
	}
}

// A prompt the other machine queued itself (it is reachable, its agent is
// working) is worded as queued there, with its queue id, never as a call
// that waits for a machine out of reach.
func TestMCPPromptQueuedOnAReachableMachine(t *testing.T) {
	a, b, _, _, _ := actPairWith(t, func(_, b *deck) {
		b.s.Queue = queue.Open(filepath.Join(b.dir, "q.json"), filestore.JSON{})
		b.s.DeckModel().Queued = readdeck.QueuedFunc(b.s.Queue.Agents)
		b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "shop api", Tool: "claude", Status: model.Running}})
	})
	a.s.Tokens = &devices.Tokens{Path: filepath.Join(a.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	chief, _, err := a.s.Tokens.Create("chief", access.Admin)
	if err != nil {
		t.Fatal(err)
	}
	a.s.LocalAddr = "127.0.0.1:7340"
	_, out := rpc(a.s.LocalHandler(), "/mcp", chief, call("send_prompt", map[string]any{"agent_id": "k3f9a2@a", "text": "made-up later", "mode": "queue"}))
	text, isErr := toolText(t, out)
	if b.s.Queue.Count("k3f9a2") != 1 {
		t.Fatalf("not queued on attic: %d", b.s.Queue.Count("k3f9a2"))
	}
	if isErr || !strings.Contains(text, `"status": "queued"`) || !strings.Contains(text, `"queue_id": "q`) || strings.Contains(text, "out of reach") {
		t.Errorf("the words for a prompt queued on a reachable machine: %s", text)
	}
}
