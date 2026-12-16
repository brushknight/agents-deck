package daemon

import (
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
)

// The app watchers' rules moved into their packages (I05); the watcher
// tests call them by the names they had here.
var (
	herdrApply     = herdr.ApplyState
	cmuxApply      = cmux.ApplyState
	screenQuestion = claude.ScreenQuestion
)
