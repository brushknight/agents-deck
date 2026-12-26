// Package cpurelease is the command behind Send them now (POST
// /admin/v1/cpu/release): the CPU guard stops holding queued prompts until
// the computer is calm again. It works on this computer only.
package cpurelease

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// CPUReleaseCommand lets the held prompts go.
type CPUReleaseCommand struct {
	Caller access.Caller // set by the transport
}

func (CPUReleaseCommand) Name() string            { return "POST /admin/v1/cpu/release" }
func (CPUReleaseCommand) Need() access.Scope      { return access.Admin }
func (CPUReleaseCommand) Surface() access.Surface { return access.Local }
func (c CPUReleaseCommand) By() access.Caller     { return c.Caller }
