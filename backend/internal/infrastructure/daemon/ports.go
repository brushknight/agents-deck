package daemon

import "github.com/brushknight/agents-deck/backend/internal/application/ports/controller"

// The ports the daemon implements for the transports.
var (
	_ controller.LocalController = (*Daemon)(nil)
	_ controller.Prompter        = (*Daemon)(nil)
	_ controller.CleanPrompter   = (*Daemon)(nil)
	_ controller.Typer           = (*Daemon)(nil)
	_ controller.Starter         = (*Daemon)(nil)
	_ controller.Restarter       = (*Daemon)(nil)
	_ controller.Restorer        = (*Daemon)(nil)
	_ controller.Handoffer       = (*Daemon)(nil)
	_ controller.Watcher         = (*Daemon)(nil)
	_ controller.StatusLiner     = (*Daemon)(nil)
)
