package main

import (
	"context"
	"log"
)

// telegram starts the Telegram bridges, on a real deck, or in a demo when
// a test asks for it.
// needs: demoMode, st, deckModel, srv, adm, wifiStore
// sets: srv.Telegram, adm.Telegram, deckModel.Notices, stopTelegram
func (w *wiring) telegram() {
	demoMode, st, dm, srv, adm, wifiStore := w.demoMode, w.st, w.deckModel, w.srv, w.adm, w.wifiStore

	// A demo never reads real messages: it runs the Telegram bridges only
	// against a stand-in Bot API on this computer (AGENTS_DECK_TELEGRAM_API,
	// for tests), with the bot tokens in wifiStore, the file keystore in the
	// demo's data folder, never the Keychain. Their prompts go to the demo's
	// simulated agents through the same Dispatch path as a real deck's.
	w.stopTelegram = func() {}
	if !*demoMode || telegramInDemo() {
		// A change reaches the dashboard (the "telegram" event) and, as
		// counts in State.notices, every screen and board.
		tg := newTelegram(srv, st, wifiStore, *demoMode, func() { adm.TelegramChanged(); st.Touch() }) // telegram.go
		srv.Telegram, adm.Telegram, dm.Notices = tg, tg, tg
		w.stopTelegram = tg.Stop
		w.run("telegram", func(ctx context.Context) {
			if err := tg.Start(ctx); err != nil {
				log.Printf("telegram: %v", err)
			}
			<-ctx.Done()
		})
	}
}
