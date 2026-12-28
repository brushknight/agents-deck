package app

import (
	"context"
	"crypto/tls"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/resultsfs"
	"log"
	"net/http"
	"os"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
)

// loadWebSessions is the dashboard's sessions, kept across restarts (as
// hashes). The one secret every browser shared before sessions were made
// per login goes: it opens nothing any more.
func loadWebSessions() *httpserver.Sessions {
	_ = os.Remove(paths.WebToken())
	return &httpserver.Sessions{Path: paths.WebSessions()}
}

// WebDeps is what the server and its listeners need.
type WebDeps struct {
	Store      *store.Store
	Deck       *deck.Model
	Ctl        controller.Controller
	Sessions   *httpserver.Sessions // the dashboard's sessions (loadWebSessions)
	LocalAddr  string
	Hats       *hats.Book
	Pets       *pets.Book
	EditConfig func(local.ConfigEdit) (string, error)
}

// WebModule is the /v1 server every transport goes through, and the
// listeners' handlers over it.
type WebModule struct {
	Server   *server.Server
	Handlers *listeners.Handlers
}

// NewWebModule builds the server and its listeners' handlers. The
// listeners start last (listen).
func NewWebModule(d WebDeps) *WebModule {
	srv := &server.Server{Store: d.Store, Deck: d.Deck, Ctl: d.Ctl, Static: web.Static(),
		WebSessions: d.Sessions, LocalAddr: d.LocalAddr, Hats: d.Hats, Pets: d.Pets,
		Devices: &devices.Registry{Path: paths.Devices(), Files: filestore.JSON{}}, Audit: &devices.Audit{Path: paths.Audit(), Rotate: filestore.Rename},
		Tokens:     &devices.Tokens{Path: paths.MCPTokens(), Files: filestore.JSON{}},
		AgentCalls: httpserver.AgentCalls}
	// The CLI's config.json edits come here while the service runs.
	return &WebModule{Server: srv, Handlers: &listeners.Handlers{Server: srv, EditConfig: d.EditConfig}}
}

func (a *App) wireWeb(sessions *httpserver.Sessions) {
	a.web = NewWebModule(WebDeps{Store: a.agents.Store, Deck: a.agents.Deck, Ctl: a.agents.Ctl, Sessions: sessions,
		LocalAddr: a.cfg.LocalAddr, Hats: a.hats.Book, Pets: a.hats.Pets, EditConfig: a.cfg.EditConfig})
	if !a.cfg.Demo {
		a.web.Server.ResultsFolder = resultsfs.Reader{} // a demo deck's agents' folders aren't theirs
	}
}

// ListenDeps is what the listeners need once every module is wired.
type ListenDeps struct {
	Local      controller.LocalController // the daemon (nil in a demo)
	Ctl        controller.Controller
	LocalAddr  string
	DeviceAddr string
	DeviceTLS  *tls.Config // nil: no network listener
	Version    string
}

// listen hands the app the listeners: the unix socket, the web dashboard
// on loopback and, when it is on, the device listener. They start last;
// an error from one stops the app, and they shut down on the root context.
func (m *WebModule) listen(r *runner, d ListenDeps) {
	srv := m.Server
	unix := m.unixHandler(d.Local, d.Ctl)
	r.listener("unix socket", func(ctx context.Context) error { return httpserver.ServeUnix(ctx, paths.Socket(), unix) })
	r.listener("web "+d.LocalAddr, func(ctx context.Context) error {
		return httpserver.ServeLocal(ctx, d.LocalAddr, m.Handlers.LocalHandler())
	})
	if d.DeviceTLS != nil {
		log.Printf("device listener %s: TLS 1.3, client certificates from CA %s", d.DeviceAddr, srv.CA.Fingerprint())
		r.listener("devices "+d.DeviceAddr, func(ctx context.Context) error {
			return httpserver.ServeDevice(ctx, d.DeviceAddr, d.DeviceTLS, m.Handlers.DeviceHandler())
		})
	}
	log.Printf("agentctl %s serving web on http://%s", d.Version, d.LocalAddr)
}

func (a *App) wireListeners() {
	a.web.listen(&a.runner, ListenDeps{Local: a.agents.Local, Ctl: a.agents.Ctl, LocalAddr: a.cfg.LocalAddr,
		DeviceAddr: a.cfg.DeviceAddr, DeviceTLS: a.devices.TLS, Version: a.cfg.Version})
}

// unixHandler is the unix socket's handler, with the controller its hooks
// and the CLI's starts go to (socketController).
func (m *WebModule) unixHandler(lc controller.LocalController, ctl controller.Controller) http.Handler {
	return m.Handlers.UnixHandler(socketController(lc, ctl))
}

// socketController is the controller the unix socket's hooks and the CLI's
// starts go to: the daemon's on a real deck (lc), or, on a demo deck, which
// has none, the demo's stand-in, which takes hooks and starts nothing.
func socketController(lc controller.LocalController, ctl controller.Controller) controller.LocalController {
	if lc == nil {
		return demoLocal{ctl}
	}
	return lc
}
