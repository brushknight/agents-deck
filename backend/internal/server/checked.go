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

// Audited says the listener that took the request ctx belongs to writes its
// audit line (every call that changes something): the management API's
// bus then writes none, so each command gets one line (admin.Admin.Audited).
func Audited(ctx context.Context) bool { return fromHTTP(ctx) }
