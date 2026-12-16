// Package cpuslow is the commands behind Slow it (background mode for an
// agent while the computer is busy, POST /admin/v1/cpu/slow/{id}) and Full
// speed (out of it until the next busy spell, POST
// /admin/v1/cpu/full-speed/{id}). They work on this computer only.
package cpuslow

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// CPUSlowCommand puts agent AgentID in background mode.
type CPUSlowCommand struct {
	AgentID string        // as the path has it
	Caller  access.Caller // set by the transport
}

func (CPUSlowCommand) Name() string            { return "POST /admin/v1/cpu/slow/{id}" }
func (CPUSlowCommand) Need() access.Scope      { return access.Admin }
func (CPUSlowCommand) Surface() access.Surface { return access.Local }
func (c CPUSlowCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the agent as the path has it.
func (c CPUSlowCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.AgentID, 1) }

// CPUFullSpeedCommand takes agent AgentID out of background mode.
type CPUFullSpeedCommand struct {
	AgentID string        // as the path has it
	Caller  access.Caller // set by the transport
}

func (CPUFullSpeedCommand) Name() string            { return "POST /admin/v1/cpu/full-speed/{id}" }
func (CPUFullSpeedCommand) Need() access.Scope      { return access.Admin }
func (CPUFullSpeedCommand) Surface() access.Surface { return access.Local }
func (c CPUFullSpeedCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the agent as the path has it.
func (c CPUFullSpeedCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.AgentID, 1) }
