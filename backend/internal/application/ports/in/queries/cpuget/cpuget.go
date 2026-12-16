// Package cpuget is the query for the CPU page (GET /admin/v1/cpu[?top=N]):
// the service's CPU use and its helpers', the whole machine's, and with top
// its N biggest users. It works on this computer only.
package cpuget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// CPUGetQuery asks for the CPU page.
type CPUGetQuery struct {
	Top    string        // ?top= as the request has it: "" for none
	Caller access.Caller // set by the transport
}

func (CPUGetQuery) Name() string            { return "GET /admin/v1/cpu" }
func (CPUGetQuery) Need() access.Scope      { return access.Admin }
func (CPUGetQuery) Surface() access.Surface { return access.Local }
func (q CPUGetQuery) By() access.Caller     { return q.Caller }
