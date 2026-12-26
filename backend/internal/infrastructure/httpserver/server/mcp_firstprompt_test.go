package server

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// start_agent whose new agent asks to trust its folder first: the first
// prompt waits in the agent's queue (typed in once the question is answered
// and the agent is idle), and the answer says so, with the question.
func TestMCPStartAgentQueuesTheFirstPromptWhileItAsks(t *testing.T) {
	s, ctl, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"), filestore.JSON{})
	ctl.asks = true
	_, out := rpc(s.LocalHandler(), "/mcp", tok["chief"], call("start_agent", map[string]any{"folder": "/work/app", "prompt": "fix the tests"}))
	text, isErr := toolText(t, out)
	var res struct {
		Prompted bool   `json:"prompted"`
		Queued   string `json:"queued"`
		Note     string `json:"note"`
		Waiting  *struct {
			ID string `json:"promptId"`
		} `json:"waiting"`
	}
	if err := json.Unmarshal([]byte(text), &res); isErr || err != nil {
		t.Fatalf("start_agent: %s", text)
	}
	items := s.Queue.List("n1")
	if res.Prompted || res.Queued == "" || res.Waiting == nil || res.Waiting.ID != "t1" || len(items) != 1 || items[0].ID != res.Queued || items[0].Text != "fix the tests" {
		t.Fatalf("start_agent: %s; queue %+v", text, items)
	}
	if len(ctl.prompted) != 0 {
		t.Errorf("typed into an agent that asks: %v", ctl.prompted)
	}
}
