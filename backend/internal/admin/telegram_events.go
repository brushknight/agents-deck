package admin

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
