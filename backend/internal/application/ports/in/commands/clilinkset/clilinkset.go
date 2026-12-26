// Package clilinkset is the command that adds or removes the agentctl command for
// terminals: the link to this agentctl in my PATH folder.
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package clilinkset

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// CLILinkSetCommand adds or removes the link, as its body says
// ({"installed": true|false}).
type CLILinkSetCommand struct {
	Body   io.Reader     // the JSON body; read only once the bus let it through
	Caller access.Caller // set by the transport
}

func (CLILinkSetCommand) Name() string            { return "POST /admin/v1/cli" }
func (CLILinkSetCommand) Need() access.Scope      { return access.Admin }
func (CLILinkSetCommand) Surface() access.Surface { return access.Local }
func (c CLILinkSetCommand) By() access.Caller     { return c.Caller }
