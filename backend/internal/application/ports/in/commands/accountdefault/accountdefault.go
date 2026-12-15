// Package accountdefault is the command that picks the Claude account new
// agents start in (agentctl accounts default). It works on this computer
// only: the management API is never on the network listener, and the bus
// refuses it from the network all the same.
package accountdefault

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// AccountDefaultCommand makes an account the one new agents start in.
type AccountDefaultCommand struct {
	Account string        // the account's name
	Caller  access.Caller // set by the transport
}

func (AccountDefaultCommand) Name() string            { return "POST /admin/v1/accounts/{name}/default" }
func (AccountDefaultCommand) Need() access.Scope      { return access.Admin }
func (AccountDefaultCommand) Surface() access.Surface { return access.Local }
func (c AccountDefaultCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the account as the path has it.
func (c AccountDefaultCommand) Action() string {
	return strings.Replace(c.Name(), "{name}", c.Account, 1)
}
