package main

import (
	"fmt"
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
// needs: st, ctl, webSession, cfg, book, petBook
// sets: srv
func (w *wiring) server() {
	st, ctl, webSession, cfg, book, petBook := w.st, w.ctl, w.webSession, w.cfg, w.book, w.petBook

	srv := &server.Server{Store: st, Ctl: ctl, Static: web.Static(),
		WebSession: webSession, LocalAddr: cfg.LocalAddr, Hats: book, Pets: petBook,
		Devices: &devices.Registry{Path: paths.Devices(), Files: filestore.JSON{}}, Audit: &devices.Audit{Path: paths.Audit()},
		Tokens: &devices.Tokens{Path: paths.MCPTokens(), Files: filestore.JSON{}},
		// The CLI's config.json edits come here while the service runs.
		EditConfig: applyConfigEdit}

	w.srv = srv
}

// listen starts the listeners: the unix socket, the web dashboard on
// loopback and, when it is on, the device listener. Their errors go to errc.
// needs: lc, ctl, srv, cfg, deviceTLS
// sets: nothing; it starts the listeners
func (w *wiring) listen(errc chan error) {
	lc, ctl, srv, cfg, deviceTLS := w.lc, w.ctl, w.srv, w.cfg, w.deviceTLS

	if lc != nil {
		go func() { errc <- fmt.Errorf("unix socket: %w", server.ServeUnix(paths.Socket(), srv.UnixHandler(lc))) }()
	} else {
		go func() {
			errc <- fmt.Errorf("unix socket: %w", server.ServeUnix(paths.Socket(), srv.UnixHandler(demoLocal{ctl})))
		}()
	}
	go func() {
		errc <- fmt.Errorf("web %s: %w", cfg.LocalAddr, server.ServeLocal(cfg.LocalAddr, srv.LocalHandler()))
	}()
	if deviceTLS != nil {
		log.Printf("device listener %s: TLS 1.3, client certificates from CA %s", cfg.DeviceAddr, srv.CA.Fingerprint())
		go func() {
			errc <- fmt.Errorf("devices %s: %w", cfg.DeviceAddr, server.ServeDevice(cfg.DeviceAddr, deviceTLS, srv.DeviceHandler()))
		}()
	}
	log.Printf("agentctl %s serving web on http://%s", version, cfg.LocalAddr)
}
