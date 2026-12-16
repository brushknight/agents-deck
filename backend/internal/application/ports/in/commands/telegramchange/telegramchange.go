// Package telegramchange is the command that changes a Telegram bridge as its body
// says: set a bot up, pair, link a chat, approve a chat, turn a bridge off
// (telegram.Request). The bot token it may carry never reaches an answer,
// an audit line or the log (a malformed token's bad escape aside, as before).
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package telegramchange

import (
	"io"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// TelegramChangeCommand changes a Telegram bridge.
type TelegramChangeCommand struct {
	Body   io.Reader     // the JSON body; read only once the bus let it through
	Caller access.Caller // set by the transport
}

func (TelegramChangeCommand) Name() string            { return "POST /admin/v1/telegram" }
func (TelegramChangeCommand) Need() access.Scope      { return access.Admin }
func (TelegramChangeCommand) Surface() access.Surface { return access.Local }
func (c TelegramChangeCommand) By() access.Caller     { return c.Caller }
