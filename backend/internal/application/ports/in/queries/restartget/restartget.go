// Package restartget is the query for an agent's latest restart:
// restarting while it runs, then restarted or failed, and why (GET
// /admin/v1/agents/{id}/restart; agentctl restart waits on it). It works
// on this computer only.
package restartget

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// RestartGetQuery asks how agent AgentID's latest restart went.
type RestartGetQuery struct {
	AgentID string        // as the path has it
	Caller  access.Caller // set by the transport
}

func (RestartGetQuery) Name() string            { return "GET /admin/v1/agents/{id}/restart" }
func (RestartGetQuery) Need() access.Scope      { return access.Admin }
func (RestartGetQuery) Surface() access.Surface { return access.Local }
func (q RestartGetQuery) By() access.Caller     { return q.Caller }

// Action is its audit action, with the agent as the path has it.
func (q RestartGetQuery) Action() string { return strings.Replace(q.Name(), "{id}", q.AgentID, 1) }
