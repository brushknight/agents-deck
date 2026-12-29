// Package handoverget is the query for the handovers arriving on this
// machine now and how far each has got (GET /admin/v1/handovers;
// agentctl handover prints it while a move runs). It works on this
// computer only.
package handoverget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// HandoverGetQuery asks for the moves arriving here now.
type HandoverGetQuery struct {
	Caller access.Caller // set by the transport
}

func (HandoverGetQuery) Name() string            { return "GET /admin/v1/handovers" }
func (HandoverGetQuery) Need() access.Scope      { return access.Admin }
func (HandoverGetQuery) Surface() access.Surface { return access.Local }
func (q HandoverGetQuery) By() access.Caller     { return q.Caller }
