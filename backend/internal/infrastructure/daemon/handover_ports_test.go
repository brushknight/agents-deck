package daemon

import "github.com/brushknight/agents-deck/backend/internal/application/ports/controller"

// The daemon is the handover's Mover, every method of it.
var _ controller.Mover = (*Daemon)(nil)
