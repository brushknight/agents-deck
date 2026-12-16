// Package sessionevent is the command that folds one event a harness's hook
// reported (Claude Code's hooks, through agentctl hook) into its agent.
package sessionevent

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// SessionEventCommand is one hook payload for an agent: AgentID as the
// hook named it ("" when it named none: the agent is then found by the
// session id in the payload), and the payload as it came. The unix socket
// sends it (POST /hook); it works on this computer only.
//
// It names no agent to the bus, so it never waits for an agent's lock: a
// hook is folded in the moment it comes, in the order hooks come, even
// while a prompt is being typed into that agent.
type SessionEventCommand struct {
	AgentID string
	Body    []byte
	Caller  access.Caller // set by the transport
}

func (SessionEventCommand) Name() string            { return "POST /hook" }
func (SessionEventCommand) Need() access.Scope      { return access.Admin }
func (SessionEventCommand) Surface() access.Surface { return access.Local }
func (c SessionEventCommand) By() access.Caller     { return c.Caller }
