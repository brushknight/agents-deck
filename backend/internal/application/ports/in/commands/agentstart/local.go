package agentstart

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// LocalStartCommand starts a new agent from this computer (agentctl new and
// agentctl sim: POST /local/agents on the unix socket), with every option
// the CLI gave, the simulated agents' too: Opts is the body as it came, and
// it reaches the controller whole. It works on this computer only.
type LocalStartCommand struct {
	Opts   controller.CreateOpts
	Caller access.Caller // set by the transport
}

func (LocalStartCommand) Name() string            { return "POST /local/agents" }
func (LocalStartCommand) Need() access.Scope      { return access.Admin }
func (LocalStartCommand) Surface() access.Surface { return access.Local }
func (c LocalStartCommand) By() access.Caller     { return c.Caller }
