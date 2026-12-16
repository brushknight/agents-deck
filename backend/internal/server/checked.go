package server

import (
	"context"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Checked is the caller the listener that took r checked: who sent it, the
// scope it holds and where it came in. The management API asks its queries
// as this caller (admin.Admin.Caller). A request no listener checked has no
// scope, so the bus refuses it.
func Checked(r *http.Request) access.Caller { return checked(r) }

// Audited says someone up the stack writes the audit line of the call ctx
// belongs to, so the management API's bus writes none and each command
// gets one line (admin.Admin.Audited). Three places set the mark, and each
// writes the line itself: the listeners' audited wrapper, for every call
// that changes something (not a GET); Server.Prompt, for a prompt; and the
// MCP tools' calls (mcp_calls.go), for a tool's command.
func Audited(ctx context.Context) bool { return fromHTTP(ctx) }
