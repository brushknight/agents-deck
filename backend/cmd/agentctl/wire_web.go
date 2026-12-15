package main

import (
	"context"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/web"
)

// loadWebSession loads the dashboard's session secret, or makes one.
// needs: nothing
// sets: webSession
func (w *wiring) loadWebSession() error {
	webSession, err := server.LoadOrCreateSecret(paths.WebToken())
	if err != nil {
		return err
	}

	w.webSession = webSession
	return nil
}

// server builds the /v1 server every transport goes through.
// needs: st, deckModel, ctl, webSession, cfg, book, petBook
// sets: srv
func (w *wiring) server() {
	st, dm, ctl, webSession, cfg, book, petBook := w.st, w.deckModel, w.ctl, w.webSession, w.cfg, w.book, w.petBook

	srv := &server.Server{Store: st, Deck: dm, Ctl: ctl, Static: web.Static(),
		WebSession: webSession, LocalAddr: cfg.LocalAddr, Hats: book, Pets: petBook,
		Devices: &devices.Registry{Path: paths.Devices(), Files: filestore.JSON{}}, Audit: &devices.Audit{Path: paths.Audit()},
		Tokens: &devices.Tokens{Path: paths.MCPTokens(), Files: filestore.JSON{}},
		// The CLI's config.json edits come here while the service runs.
		EditConfig: applyConfigEdit}

	w.srv = srv
}

// listen hands serve the listeners: the unix socket, the web dashboard on
// loopback and, when it is on, the device listener. They start last; an
// error from one stops serve, and they shut down on the root context.
// needs: lc, ctl, srv, cfg, deviceTLS
// sets: nothing; serve starts the listeners
func (w *wiring) listen() {
	lc, ctl, srv, cfg, deviceTLS := w.lc, w.ctl, w.srv, w.cfg, w.deviceTLS

	unix := srv.UnixHandler(lc)
	if lc == nil {
		unix = srv.UnixHandler(demoLocal{ctl})
	}
	w.listener("unix socket", func(ctx context.Context) error { return server.ServeUnix(ctx, paths.Socket(), unix) })
	w.listener("web "+cfg.LocalAddr, func(ctx context.Context) error {
		return server.ServeLocal(ctx, cfg.LocalAddr, srv.LocalHandler())
	})
	if deviceTLS != nil {
		log.Printf("device listener %s: TLS 1.3, client certificates from CA %s", cfg.DeviceAddr, srv.CA.Fingerprint())
		w.listener("devices "+cfg.DeviceAddr, func(ctx context.Context) error {
			return server.ServeDevice(ctx, cfg.DeviceAddr, deviceTLS, srv.DeviceHandler())
		})
	}
	log.Printf("agentctl %s serving web on http://%s", version, cfg.LocalAddr)
}
