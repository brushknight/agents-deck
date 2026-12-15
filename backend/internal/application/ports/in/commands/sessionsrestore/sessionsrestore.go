// Package sessionsrestore is the command that brings back agents lost with the tmux server.
package sessionsrestore

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// SessionsRestoreCommand brings back agents lost with the tmux server.
type SessionsRestoreCommand struct {
	IDs    []string      // the agents to bring back; none: every lost one
	Caller access.Caller // set by the transport
}

func (SessionsRestoreCommand) Name() string            { return "POST /v1/restore" }
func (SessionsRestoreCommand) Need() access.Scope      { return access.Admin }
func (SessionsRestoreCommand) Surface() access.Surface { return access.Network }
func (c SessionsRestoreCommand) By() access.Caller     { return c.Caller }
