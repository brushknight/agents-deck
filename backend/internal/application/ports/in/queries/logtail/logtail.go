// Package logtail is the query for the last lines of the service's log,
// with names, folders and addresses left out.
package logtail

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// LogTailQuery asks for the last lines of the log, redacted. It works on
// this computer only.
type LogTailQuery struct {
	Caller access.Caller // set by the transport
}

// Name: it has no route of its own. The diagnostics report carries the
// tail, so it needs what GET /admin/v1/diagnostics needs.
func (LogTailQuery) Name() string            { return "log tail" }
func (LogTailQuery) Need() access.Scope      { return access.Admin }
func (LogTailQuery) Surface() access.Surface { return access.Local }
func (c LogTailQuery) By() access.Caller     { return c.Caller }

// Action is the audit action of a refused query: the route that gives the
// tail.
func (LogTailQuery) Action() string { return "GET /admin/v1/diagnostics" }
