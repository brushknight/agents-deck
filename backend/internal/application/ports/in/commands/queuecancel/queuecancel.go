// Package queuecancel is the command that takes a queued prompt back before
// it is typed in.
package queuecancel

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// QueueCancelCommand takes queued prompt QueueID of agent AgentID back.
type QueueCancelCommand struct {
	AgentID string
	QueueID string
	Caller  access.Caller // set by the transport
}

func (QueueCancelCommand) Name() string            { return "POST /v1/agents/{id}/queue/{qid}/cancel" }
func (QueueCancelCommand) Need() access.Scope      { return access.Act }
func (QueueCancelCommand) Surface() access.Surface { return access.Network }
func (c QueueCancelCommand) By() access.Caller     { return c.Caller }
func (c QueueCancelCommand) Agent() string         { return c.AgentID }

// Unlocked: taking a prompt out of the deck's queue types nothing.
func (QueueCancelCommand) Unlocked() {}
