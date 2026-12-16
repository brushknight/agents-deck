// Package paircode is the command that makes a one-time pairing code, which
// a phone or panel trades for its own certificate on the network listener
// (POST /admin/v1/pair). The code is a credential: it is in the answer
// only, never in an audit line or the log. It works on this computer only.
package paircode

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// PairCodeCommand makes a code; Body is the request's JSON, {"name",
// "scope"}, which the service reads (at most 4096 bytes).
type PairCodeCommand struct {
	Body   io.Reader
	Caller access.Caller // set by the transport
}

func (PairCodeCommand) Name() string            { return "POST /admin/v1/pair" }
func (PairCodeCommand) Need() access.Scope      { return access.Admin }
func (PairCodeCommand) Surface() access.Surface { return access.Local }
func (c PairCodeCommand) By() access.Caller     { return c.Caller }
