// Package queuelist is the query for the prompts queued for an agent.
package queuelist

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// QueueListQuery asks for the prompts queued for agent AgentID, next first.
type QueueListQuery struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (QueueListQuery) Name() string            { return "GET /v1/agents/{id}/queue" }
func (QueueListQuery) Need() access.Scope      { return access.View }
func (QueueListQuery) Surface() access.Surface { return access.Network }
func (c QueueListQuery) By() access.Caller     { return c.Caller }
func (c QueueListQuery) Agent() string         { return c.AgentID }
