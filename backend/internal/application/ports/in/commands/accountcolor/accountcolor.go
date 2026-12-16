// Package accountcolor is the command that gives a Claude account its
// colour, one of the hat colours. It works on this computer only: the
// management API is never on the network listener, and the bus refuses it
// from the network all the same.
package accountcolor

import (
	"io"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// AccountColorCommand sets an account's colour.
type AccountColorCommand struct {
	Account string        // the account's name
	Body    io.Reader     // {"color"}; read only once the bus let it through
	Caller  access.Caller // set by the transport
}

func (AccountColorCommand) Name() string            { return "POST /admin/v1/accounts/{name}/color" }
func (AccountColorCommand) Need() access.Scope      { return access.Admin }
func (AccountColorCommand) Surface() access.Surface { return access.Local }
func (c AccountColorCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the account as the path has it.
func (c AccountColorCommand) Action() string {
	return strings.Replace(c.Name(), "{name}", c.Account, 1)
}
