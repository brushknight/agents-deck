// Package telegramget is the query for the Telegram bridges as Settings shows them.
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package telegramget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// TelegramGetQuery asks for every Telegram bridge, or one.
type TelegramGetQuery struct {
	Bridge string        // only this bridge ("": every one)
	Recent bool          // with the newest deliveries of each
	Caller access.Caller // set by the transport
}

func (TelegramGetQuery) Name() string            { return "GET /admin/v1/telegram" }
func (TelegramGetQuery) Need() access.Scope      { return access.Admin }
func (TelegramGetQuery) Surface() access.Surface { return access.Local }
func (c TelegramGetQuery) By() access.Caller     { return c.Caller }
