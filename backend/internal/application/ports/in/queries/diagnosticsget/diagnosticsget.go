// Package diagnosticsget is the query for the diagnostics report: the text
// behind Copy a report, the tail of the log and a few counts.
package diagnosticsget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// DiagnosticsGetQuery asks for the diagnostics report. It works on this
// computer only: the report and the log never leave it through the deck.
type DiagnosticsGetQuery struct {
	Caller access.Caller // set by the transport
}

func (DiagnosticsGetQuery) Name() string            { return "GET /admin/v1/diagnostics" }
func (DiagnosticsGetQuery) Need() access.Scope      { return access.Admin }
func (DiagnosticsGetQuery) Surface() access.Surface { return access.Local }
func (c DiagnosticsGetQuery) By() access.Caller     { return c.Caller }
