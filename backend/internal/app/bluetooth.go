package app

import (
	"context"

	carrier "github.com/brushknight/agents-deck/backend/internal/infrastructure/ble"
	"github.com/brushknight/agents-deck/backend/internal/link"
	"github.com/brushknight/agents-deck/backend/internal/server"
)

// newBluetooth makes the Bluetooth helper (deck-ble next to agentctl, or
// $AGENTS_DECK_BLE_HELPER) and the links to the boards added over
// Bluetooth; run runs both until ctx ends. Without a helper (or in demo
// mode) they do nothing and say so when asked.
func newBluetooth(srv *server.Server, hub *link.Hub, demo bool) (u *link.Uplinks, run func(ctx context.Context)) {
	c := &carrier.Central{Path: carrier.Find()}
	if demo {
		c.Path = ""
	}
	u = &link.Uplinks{Central: c, Deck: link.ServerDeck{S: srv}, Hub: hub, Devices: srv.Devices, Audit: srv.Audit.Log}
	return u, func(ctx context.Context) {
		done := make(chan struct{})
		go func() { c.Run(ctx); close(done) }()
		u.Run(ctx)
		<-done
	}
}
