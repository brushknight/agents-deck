package agentrestart

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// AgentRestartPageCommand restarts one agent from the Settings page or
// agentctl restart (POST /admin/v1/agents/{id}/restart). It works on this
// computer only: the management API is never on the network listener, and
// the bus refuses it from the network all the same.
type AgentRestartPageCommand struct {
	AgentID string
	Force   bool          // also an agent that is working or asks a question
	Dry     bool          // only say what would happen
	Caller  access.Caller // set by the transport
}

func (AgentRestartPageCommand) Name() string            { return "POST /admin/v1/agents/{id}/restart" }
func (AgentRestartPageCommand) Need() access.Scope      { return access.Admin }
func (AgentRestartPageCommand) Surface() access.Surface { return access.Local }
func (c AgentRestartPageCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the agent as the path has it. It waits
// for no agent's lock: a restart answers at once and takes the lock itself
// when it stops the agent.
func (c AgentRestartPageCommand) Action() string {
	return strings.Replace(c.Name(), "{id}", c.AgentID, 1)
}

// IdleRestartPageCommand restarts every idle agent from the Settings page
// or agentctl restart --idle (POST /admin/v1/agents/restart-idle). It works
// on this computer only.
type IdleRestartPageCommand struct {
	DryRun bool          // only say what would happen
	Caller access.Caller // set by the transport
}

func (IdleRestartPageCommand) Name() string            { return "POST /admin/v1/agents/restart-idle" }
func (IdleRestartPageCommand) Need() access.Scope      { return access.Admin }
func (IdleRestartPageCommand) Surface() access.Surface { return access.Local }
func (c IdleRestartPageCommand) By() access.Caller     { return c.Caller }
