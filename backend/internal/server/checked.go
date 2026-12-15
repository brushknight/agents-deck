package server

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Checked is the caller the listener that took r checked: who sent it, the
// scope it holds and where it came in. The management API asks its queries
// as this caller (admin.Admin.Caller). A request no listener checked has no
// scope, so the bus refuses it.
func Checked(r *http.Request) access.Caller { return checked(r) }
