// Package agentrestart is the commands that restart agents on their own conversation, so their
// connectors and tools load again.
package agentrestart

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentRestartCommand restarts one agent. It has no route: the MCP tool
// restart_agent sends it, so its name is the tool's audit action.
type AgentRestartCommand struct {
	AgentID string
	Force   bool          // also an agent that is working or asks a question
	Dry     bool          // only say what would happen (a restart another machine sent)
	Caller  access.Caller // set by the transport
}

func (AgentRestartCommand) Name() string            { return "mcp restart_agent" }
func (AgentRestartCommand) Need() access.Scope      { return access.Admin }
func (AgentRestartCommand) Surface() access.Surface { return access.Network }
func (c AgentRestartCommand) By() access.Caller     { return c.Caller }
func (c AgentRestartCommand) Agent() string         { return c.AgentID }

// Unlocked: a restart answers at once and runs a second later, detached;
// the part that stops the agent and starts it again takes the agent's lock
// itself (daemon.restartNow), so it still waits for a prompt being typed.
// Waiting here too would hold the answer up behind that prompt.
func (AgentRestartCommand) Unlocked() {}

// IdleRestartCommand restarts every idle agent the deck can restart, one
// at a time. The MCP tool restart_idle_agents sends it.
type IdleRestartCommand struct {
	DryRun bool          // only say what would happen
	Caller access.Caller // set by the transport
}

func (IdleRestartCommand) Name() string            { return "mcp restart_idle_agents" }
func (IdleRestartCommand) Need() access.Scope      { return access.Admin }
func (IdleRestartCommand) Surface() access.Surface { return access.Network }
func (c IdleRestartCommand) By() access.Caller     { return c.Caller }
