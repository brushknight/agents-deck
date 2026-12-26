package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// restartCtl is mcpCtl plus a fake Restarter that records what it was asked.
type restartCtl struct {
	*mcpCtl
	asked []string
}

func (c *restartCtl) Restart(id string, force, dry bool) model.RestartResult {
	c.asked = append(c.asked, id)
	if id == "busy" && !force {
		return model.RestartResult{ID: id, Result: model.RestartSkipped, Reason: "busy: working"}
	}
	return model.RestartResult{ID: id, Title: id, Result: model.RestartStarted}
}

func (c *restartCtl) RestartIdle(dry bool) []model.RestartResult {
	r := model.RestartStarted
	if dry {
		r = model.RestartWould
	}
	c.asked = append(c.asked, "idle")
	return []model.RestartResult{{ID: "a1", Result: r}, {ID: "busy", Result: model.RestartSkipped, Reason: "busy: working"}}
}

// restart_agent and restart_idle_agents: admin scope only, per-agent results.
func TestMCPRestartTools(t *testing.T) {
	s, ctl, tok := newMCPServer(t)
	rc := &restartCtl{mcpCtl: ctl}
	s.Ctl = rc
	h := s.LocalHandler()

	for _, who := range []string{"looker", "doer"} {
		_, out := rpc(h, "/mcp", tok[who], call("restart_agent", map[string]any{"agent_id": "busy"}))
		if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, "needs admin") {
			t.Errorf("%s: %v %s", who, isErr, text)
		}
	}
	if len(rc.asked) != 0 {
		t.Fatalf("a non-admin token reached the restarter: %v", rc.asked)
	}
	_, out := rpc(h, "/mcp", tok["chief"], call("restart_agent", map[string]any{"agent_id": "busy"}))
	text, isErr := toolText(t, out)
	var r model.RestartResult
	if json.Unmarshal([]byte(text), &r) != nil || isErr || r.Result != model.RestartSkipped || r.Reason != "busy: working" {
		t.Fatalf("restart_agent busy: %v %s", isErr, text)
	}
	_, out = rpc(h, "/mcp", tok["chief"], call("restart_agent", map[string]any{"agent_id": "busy", "force": true}))
	if text, _ := toolText(t, out); !strings.Contains(text, `"result":"restarting"`) {
		t.Fatalf("restart_agent forced: %s", text)
	}
	_, out = rpc(h, "/mcp", tok["chief"], call("restart_idle_agents", map[string]any{"dry_run": true}))
	text, _ = toolText(t, out)
	var all struct{ Results []model.RestartResult }
	if json.Unmarshal([]byte(text), &all) != nil || len(all.Results) != 2 || all.Results[0].Result != model.RestartWould || all.Results[1].Reason != "busy: working" {
		t.Fatalf("restart_idle_agents: %s", text)
	}
	_, out = rpc(h, "/mcp", tok["chief"], call("restart_agent", map[string]any{}))
	if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, "agent_id is required") {
		t.Fatalf("no agent_id: %s", text)
	}
}
