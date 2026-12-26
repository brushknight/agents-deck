package admin

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/telegramchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/telegramget"
)

// The Telegram bridges in Settings are the chat service's
// (services/chat, chat_bridges.go) over Telegram (telegram.Service, the
// same calls as /local/telegram on the unix socket). The handlers ask its
// query or send its command marked Local, as the caller the listener
// checked. A bot token arrives only in a change's body and goes no further
// than the bridges.

// telegramList: GET /admin/v1/telegram[?bridge=<id>][&recent=1].
func (a *Admin) telegramList(w http.ResponseWriter, r *http.Request) {
	q := telegramget.TelegramGetQuery{Bridge: r.URL.Query().Get("bridge"), Recent: r.URL.Query().Get("recent") != "",
		Caller: a.caller(r)}
	v, err := bus.Ask[telegramget.TelegramGetQuery, any](r.Context(), a.queries(), q)
	if err != nil {
		writeQueryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// telegramChange: POST /admin/v1/telegram {"op", "bridge", ...}.
func (a *Admin) telegramChange(w http.ResponseWriter, r *http.Request) {
	m := telegramchange.TelegramChangeCommand{Body: r.Body, Caller: a.caller(r)}
	if v, ok := send[telegramchange.TelegramChangeCommand, any](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, v)
	}
}

// TelegramChanged tells every open GET /admin/v1/events stream that the
// Telegram bridges changed: a chat asked for approval, one was approved or
// denied, or an alert opened or closed. The "telegram" event carries no
// names: the dashboard reads GET /admin/v1/telegram again.
func (a *Admin) TelegramChanged() {
	a.tgMu.Lock()
	defer a.tgMu.Unlock()
	for ch := range a.tgSubs {
		select {
		case ch <- struct{}{}:
		default: // one waiting is enough
		}
	}
}

func (a *Admin) telegramSubscribe() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	a.tgMu.Lock()
	if a.tgSubs == nil {
		a.tgSubs = map[chan struct{}]bool{}
	}
	a.tgSubs[ch] = true
	a.tgMu.Unlock()
	return ch, func() {
		a.tgMu.Lock()
		delete(a.tgSubs, ch)
		a.tgMu.Unlock()
	}
}
