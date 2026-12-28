package node

import (
	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
)

// viewState is this machine's part in viewing: the service that keeps its
// view password (services/view). nil: this machine can't be viewed, and
// has no view password to set.
type viewState struct {
	Views *viewsvc.Service
}
