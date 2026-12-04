package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// Restarter restarts agents on their own conversation, so their connectors
// and tools load again (daemon.Daemon, or the demo's simulated agents). A
// restart always resumes the agent's session; it never starts a new one.
type Restarter interface {
	Restart(id string, force, dry bool) model.RestartResult
	RestartIdle(dry bool) []model.RestartResult
}

var restartTools = []mcpTool{
	{Name: "restart_agent", Title: "Restart an agent",
		Description: "Restarts an agent on ITS OWN conversation (claude --resume), so its connectors and MCP tools load again, " +
			"for example after an MCP server added tools. The same agent id, title, folder, account and hat; context and history are kept. " +
			"It never starts a new conversation: an agent with no session to resume fails before anything is touched. " +
			"Idle agents only unless force (working or waiting on a question). It starts a second after this answers, " +
			"so an agent can restart itself. Shells, Codex and sessions the deck didn't start are skipped. Needs scope admin.",
		InputSchema: schema([]string{"agent_id"}, map[string]any{
			"agent_id": agentIDProp,
			"force":    prop("boolean", "Also restart an agent that is working or waiting on a question (default false)."),
		})},
	{Name: "restart_idle_agents", Title: "Restart every idle agent",
		Description: "Restarts every idle Claude agent the deck started, one at a time, each on its own conversation (claude --resume), " +
			"so their connectors and MCP tools load again. Returns each agent's result: restarting, or skipped or failed and why. " +
			"With dry_run, only says what would happen. It never starts a new conversation. Needs scope admin.",
		InputSchema: schema(nil, map[string]any{
			"dry_run": prop("boolean", "Only list what would be restarted (default false)."),
		})},
}

func init() {
	mcpToolFuncs["restart_agent"] = toolRestartAgent
	mcpToolFuncs["restart_idle_agents"] = toolRestartIdle
	mcpTools = append(mcpTools, restartTools...)
}

func (s *Server) restarter(who devices.Device, tool string) (Restarter, error) {
	if !who.Scope.Allows(devices.Admin) {
		return nil, fmt.Errorf("%s may %s, %s needs admin: create a token with scope admin in Settings, MCP", who.Name, who.Scope, tool)
	}
	r, ok := s.Ctl.(Restarter)
	if !ok {
		return nil, errors.New("restarting agents is not available on this service")
	}
	return r, nil
}

func toolRestartAgent(s *Server, who devices.Device, a mcpArgs) (string, error) {
	r, err := s.restarter(who, "restart_agent")
	if err != nil {
		return "", err
	}
	id := a.str("agent_id")
	if id == "" {
		return "", errors.New("agent_id is required (list_agents shows them)")
	}
	res := r.Restart(id, a.flag("force"), false)
	s.auditRestart(who, res)
	if res.Result == model.RestartStarted {
		s.recordTraffic(who.Name, id, traffic.KindRestart)
	}
	b, _ := json.Marshal(res)
	return string(b), nil
}

func toolRestartIdle(s *Server, who devices.Device, a mcpArgs) (string, error) {
	r, err := s.restarter(who, "restart_idle_agents")
	if err != nil {
		return "", err
	}
	dry := a.flag("dry_run")
	results := r.RestartIdle(dry)
	if !dry {
		for _, res := range results {
			s.auditRestart(who, res)
		}
	}
	b, _ := json.Marshal(map[string]any{"results": results})
	return string(b), nil
}

// auditRestart: who asked for which restart, and what it answered (the
// outcome is logged again when it finishes).
func (s *Server) auditRestart(who devices.Device, res model.RestartResult) {
	if s.Audit == nil {
		return
	}
	code := http.StatusAccepted
	switch res.Result {
	case model.RestartSkipped:
		code = http.StatusConflict
	case model.RestartFailed:
		code = http.StatusUnprocessableEntity
	}
	detail := res.Result
	if res.Reason != "" {
		detail += ": " + res.Reason
	}
	s.Audit.Log(devices.AuditEntry{Device: who.Name, Action: "restart agent " + res.ID, Status: code, Detail: detail})
}
