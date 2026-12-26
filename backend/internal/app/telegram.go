package app

import (
	"context"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// TelegramDeps is what the Telegram bridges need.
type TelegramDeps struct {
	Demo   bool
	Store  *store.Store
	Deck   *deck.Model
	Server *server.Server
	Admin  *admin.Admin
	Keys   pki.Keystore // the bot tokens' store (LinkModule.WifiStore)
}

// TelegramModule is the Telegram bridges: Server.Telegram, Admin.Telegram
// and the deck's notices (Deck.Notices), when they run.
type TelegramModule struct {
	// Stop stops the bridges; it does nothing when none run.
	Stop func()
}

// NewTelegramModule starts the Telegram bridges, on a real deck, or in a
// demo when a test asks for it.
func NewTelegramModule(r *runner, d TelegramDeps) *TelegramModule {
	st, dm, srv, adm := d.Store, d.Deck, d.Server, d.Admin
	// A demo never reads real messages: it runs the Telegram bridges only
	// against a stand-in Bot API on this computer (AGENTS_DECK_TELEGRAM_API,
	// for tests), with the bot tokens in Keys, the file keystore in the
	// demo's data folder, never the Keychain. Their prompts go to the demo's
	// simulated agents through the same bus as a real deck's.
	m := &TelegramModule{Stop: func() {}}
	if !d.Demo || telegramInDemo() {
		// A change reaches the dashboard (the "telegram" event) and, as
		// counts in State.notices, every screen and board.
		tg := newTelegram(srv, st, d.Keys, d.Demo, func() { adm.TelegramChanged(); st.Touch() }) // telegram_bridges.go
		srv.Telegram, adm.Telegram, dm.Notices = tg, tg, tg
		m.Stop = tg.Stop
		r.run("telegram", func(ctx context.Context) {
			if err := tg.Start(ctx); err != nil {
				log.Printf("telegram: %v", err)
			}
			<-ctx.Done()
		})
	}
	return m
}

func (a *App) wireTelegram() {
	a.telegram = NewTelegramModule(&a.runner, TelegramDeps{Demo: a.cfg.Demo, Store: a.agents.Store, Deck: a.agents.Deck,
		Server: a.web.Server, Admin: a.admin.Admin, Keys: a.link.WifiStore})
}
