package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mcp"
)

// queueBy queues a prompt for the busy agent over MCP through h at path, as
// the token, with sender in AgentHeader ("" for none). It returns the tool's
// answer and who the agent's queue says sent the last prompt.
func queueBy(t *testing.T, s *Server, h http.Handler, path, token, sender string) (string, bool, string) {
	t.Helper()
	hdr := map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + token}
	if sender != "" {
		hdr[mcp.AgentHeader] = sender
	}
	w := do(h, "POST", path, call("send_prompt", map[string]any{"agent_id": "busy", "text": "check the tests", "mode": "queue"}), hdr)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	text, isErr := toolText(t, out)
	items := s.Queue.List("busy")
	if len(items) == 0 {
		return text, isErr, ""
	}
	return text, isErr, items[len(items)-1].By
}

func TestMCPSender(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"), filestore.JSON{})
	unix := s.UnixHandler(nil)

	// A deck-started agent's call (agentctl mcp sends its id): labelled.
	if _, isErr, by := queueBy(t, s, unix, "/local/mcp", tok["doer"], "ask"); isErr || by != "mcp:doer/ask" {
		t.Errorf("with the agent's id: by %q, error %v", by, isErr)
	}
	// No id (a hand-started session): works, as the token alone.
	if _, isErr, by := queueBy(t, s, unix, "/local/mcp", tok["doer"], ""); isErr || by != "mcp:doer" {
		t.Errorf("without an id: by %q, error %v", by, isErr)
	}
	// An id the deck doesn't know, or one that isn't an id: ignored, never an error.
	for _, bad := range []string{"zzz999", "../etc", "ask/../busy", strings.Repeat("a", 200)} {
		if _, isErr, by := queueBy(t, s, unix, "/local/mcp", tok["doer"], bad); isErr || by != "mcp:doer" {
			t.Errorf("id %q: by %q, error %v", bad, by, isErr)
		}
	}
	// The HTTP transport doesn't take the header: its calls stay unlabelled.
	if _, isErr, by := queueBy(t, s, s.LocalHandler(), "/mcp", tok["doer"], "ask"); isErr || by != "mcp:doer" {
		t.Errorf("over HTTP: by %q, error %v", by, isErr)
	}
	// A session the deck didn't start: matched by its Claude session id.
	s.Store.Update("ask", func(e *sessions.Entry) bool { e.SessionID = "5e55a000-0000-4000-8000-0000000000a5"; return false })
	hdr := map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + tok["doer"]}
	for sid, want := range map[string]string{"5e55a000-0000-4000-8000-0000000000a5": "mcp:doer/ask", "5e55a000-0000-4000-8000-0000000000ff": "mcp:doer", "a b": "mcp:doer"} {
		hdr[mcp.SessionHeader] = sid
		do(unix, "POST", "/local/mcp", call("send_prompt", map[string]any{"agent_id": "busy", "text": "check the tests", "mode": "queue"}), hdr)
		if items := s.Queue.List("busy"); len(items) == 0 || items[len(items)-1].By != want {
			t.Errorf("session %q: by %v, want %s", sid, items, want)
		}
	}
	// The audit log names the agent.
	if b, _ := os.ReadFile(s.Audit.Path); !strings.Contains(string(b), "mcp:doer/ask") {
		t.Errorf("the audit log doesn't name the agent:\n%s", b)
	}
}

// A label, never a permission: naming an agent (even one started with a
// stronger token) gains a view token nothing.
func TestMCPSenderGainsNoRights(t *testing.T) {
	s, ctl, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"), filestore.JSON{})
	unix := s.UnixHandler(nil)
	text, isErr, by := queueBy(t, s, unix, "/local/mcp", tok["looker"], "ask")
	if !isErr || by != "" || !strings.Contains(text, "mcp:looker/ask may view") {
		t.Errorf("a view token with an id queued a prompt: %q, error %v, by %q", text, isErr, by)
	}
	w := do(unix, "POST", "/local/mcp", call("start_agent", map[string]any{"folder": "/tmp"}),
		map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + tok["doer"], mcp.AgentHeader: "ask"})
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, "needs admin") || len(ctl.started) != 0 {
		t.Errorf("an act token with an id started an agent: %q", text)
	}
	// No token at all: the header doesn't stand in for one.
	w = do(unix, "POST", "/local/mcp", call("list_agents", nil), map[string]string{"Content-Type": "application/json", mcp.AgentHeader: "ask"})
	if w.Code != http.StatusUnauthorized {
		t.Errorf("an id without a token: %d", w.Code)
	}
}
