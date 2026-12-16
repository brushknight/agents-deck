package chat

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/telegramchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/telegramget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bridges"
)

// Bridges is the Telegram bridges as Settings manages them: every bridge's
// state (telegramget) and a change to one (telegramchange). Both need
// admin and work on this computer only. The bridges themselves are
// ports/out/bridges (telegram.Service).
type Bridges struct{ bridges bridges.Bridges }

// NewBridges is the bridges' query and command over b.
func NewBridges(b bridges.Bridges) *Bridges { return &Bridges{bridges: b} }

// RegisterBridges puts the bridges' query and command on b.
func RegisterBridges(b *bus.Bus, s *Bridges) {
	bus.Register(b, s.Get)
	bus.Register(b, s.Change)
}

// Get is every bridge, or the one the query names.
func (s *Bridges) Get(_ context.Context, q telegramget.TelegramGetQuery) (any, error) {
	return s.bridges.List(q.Bridge, q.Recent), nil
}

// Change runs the change the command's body asks for. Its body may carry
// a bot token: it goes to the bridges only, never into an answer, an
// error or the log (a malformed token's bad escape aside, as before).
func (s *Bridges) Change(ctx context.Context, c telegramchange.TelegramChangeCommand) (any, error) {
	return s.bridges.Change(ctx, c.Body)
}
