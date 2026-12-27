package mcp

import (
	"encoding/json"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
)

var restartTools = []Tool{
	{Name: "restart_agent", Title: "Restart an agent",
		Description: "Restarts an agent on ITS OWN conversation (claude --resume), so its connectors and MCP tools load again, " +
			"for example after an MCP server added tools. The same agent id, title, folder, account and hat; context and history are kept. " +
			"It never starts a new conversation: an agent with no session to resume fails before anything is touched. " +
			"Idle agents only unless force (working or waiting on a question). It starts a second after this answers, " +
			"so an agent can restart itself. Shells, Codex and sessions the deck didn't start are skipped. " +
			"Another machine's agent (<id>@<tag>) restarts on its machine. Needs scope admin.",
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

func toolRestartAgent(s *Server, who devices.Device, a mcpArgs) (string, error) {
	res, err := mcpSend[agentrestart.AgentRestartCommand, agentsvc.Restarted](s, who, "restart_agent",
		agentrestart.AgentRestartCommand{AgentID: a.str("agent_id"), Force: a.flag("force"), Caller: deviceCaller(who)})
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(res.Result)
	return string(b), nil
}

func toolRestartIdle(s *Server, who devices.Device, a mcpArgs) (string, error) {
	res, err := mcpSend[agentrestart.IdleRestartCommand, agentsvc.IdleRestarted](s, who, "restart_idle_agents",
		agentrestart.IdleRestartCommand{DryRun: a.flag("dry_run"), Caller: deviceCaller(who)})
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(map[string]any{"results": res.Results})
	return string(b), nil
}
