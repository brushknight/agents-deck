// Package listeners builds what the three listeners serve, from the
// server's parts: the unix socket (hooks, the CLI, the menu bar app), the
// dashboard on 127.0.0.1 and the network listener for paired devices, with
// its TLS config. The HTTP adapter (infrastructure/httpserver) has the
// listeners and their routes; internal/infrastructure/httpserver/server is the core they reach. It is
// the composition root's (internal/app), in a package of its own so the
// tests of the packages app wires (link, web) can build the same handlers.
package listeners

import (
	"context"
	"crypto/tls"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/device"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/events"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/handlers/machine"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mcp"
)

// ---- the handlers: internal/infrastructure/httpserver/server's tests run a copy of what follows (TestHandlersAreTheAppOnes) ----

// Handlers builds the listeners' handlers of one server, and keeps what
// they share that the server doesn't: the dashboard's one-time login codes
// and the CLI's edits of config.json.
type Handlers struct {
	Server *server.Server
	// EditConfig makes one edit of config.json the CLI sends while the
	// service runs (POST /local/config: agentctl set, link add and rm,
	// account add, default and rm), so the service stays its one writer.
	// It answers a line to show. nil: not served. Read on every request.
	EditConfig func(local.ConfigEdit) (string, error)
	logins     httpserver.Logins // the dashboard's one-time login codes
}

// api is the API's routes, where a call for another machine's agent
// (<id>@<tag>, multi-node) goes to that machine (Server.ForwardCall). The
// caller's own scope was checked already.
func (h *Handlers) api() http.Handler {
	s := h.Server
	return machine.Forwarding(h.apiRoutes(), machine.Remote{Agent: s.RemoteAgent, MayEdit: s.RemoteEdit, Forward: s.ForwardCall})
}

// apiRoutes are the API's routes, every one for this machine: nothing
// here sends a call on to another machine. The handlers are the HTTP
// adapter's, the event stream among them, which listens to the deck's
// notifier topics that have a source now.
func (h *Handlers) apiRoutes() *http.ServeMux {
	s := h.Server
	mux := http.NewServeMux()
	httpserver.Routes(mux, httpserver.Deps{Bus: s.Commands, KeepsPositions: func() bool { return s.Positions != nil },
		Notifier: s.Notifier, Topics: func() events.Topics {
			return events.Topics{Machines: s.Node != nil, Traffic: s.Traffic != nil, Links: s.Links != nil, Positions: s.Positions != nil}
		}})
	return mux
}

// audited serves next as by, the caller the listener checked, and logs
// every request that changes something under by (httpserver.Audit). The
// bus leaves a command's audit line and traffic to it, with the HTTP status.
func (h *Handlers) audited(by access.Caller, next http.Handler) http.Handler {
	s := h.Server
	return httpserver.Audit{Logs: s.LogsCall, Log: s.LogCall}.Audited(by, next)
}

// mcp is the deck as an MCP server (infrastructure/mcp) over this server,
// for POST /mcp on the dashboard and POST /local/mcp on the unix socket.
func (h *Handlers) mcp() *mcp.Server {
	s := h.Server
	return &mcp.Server{Core: s, Deps: func() mcp.Deps {
		return mcp.Deps{Store: s.Store, Devices: s.Devices, Tokens: s.Tokens, Projects: s.Projects, Queue: s.Queue, Ctl: s.Ctl}
	}}
}

// LocalHandler is the loopback dashboard (httpserver.Dashboard).
func (h *Handlers) LocalHandler() http.Handler {
	s := h.Server
	return httpserver.Dashboard(h.api(), func() httpserver.DashboardDeps {
		return httpserver.DashboardDeps{Addr: s.LocalAddr, Sessions: s.WebSessions, Logins: &h.logins, Static: s.Static,
			Admin: h.admin(), MCP: h.mcp().ServeMCP, Audited: h.audited}
	})
}

// admin is the management API, /admin/v1, with the workspace's machines
// (local.MachinesRoutes under /admin/v1: the dashboard's Machines page),
// for the dashboard and the unix socket; nil while the server has none.
func (h *Handlers) admin() http.Handler {
	s := h.Server
	if s.Admin == nil {
		return nil
	}
	machines := http.NewServeMux()
	local.MachinesRoutes(machines, func() local.Deps {
		return local.Deps{Devices: s.Devices, CA: s.CA, Audit: s.Audit, Node: s.Node}
	}, "/admin/v1")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := machines.Handler(r); pattern != "" {
			machines.ServeHTTP(w, r)
			return
		}
		s.Admin.ServeHTTP(w, r)
	})
}

// UnixHandler serves the unix socket (httpserver.Socket): the API and the
// management API as this computer, the CLI's own calls, and the hooks. A
// hook's event and a start from the CLI go on the bus to lc, this
// handler's own controller.
func (h *Handlers) UnixHandler(lc controller.LocalController) http.Handler {
	s := h.Server
	return local.Socket(h.api(), func() local.Deps { return h.localDeps(lc) },
		local.SocketDeps{Admin: h.admin(), MCP: h.mcp().ServeMCP, Audited: h.audited, Version: func() string {
			if s.Store != nil {
				return s.Store.Version
			}
			return ""
		}})
}

// localDeps is what the unix socket's own routes (/local) need, now; lc is
// the socket's controller.
func (h *Handlers) localDeps(lc controller.LocalController) local.Deps {
	s := h.Server
	return local.Deps{Devices: s.Devices, CA: s.CA, Audit: s.Audit, DeviceService: s.DeviceService,
		DeviceURL: s.DeviceURL, ServerFingerprint: s.ServerFingerprint, Node: s.Node,
		LinkUpgrade: s.LinkUpgrade, LinkStatus: s.LinkStatus, LinkWifi: s.LinkWifi, LinkWifiDefault: s.LinkWifiDefault,
		LinkWifiUseDefault: s.LinkWifiUseDefault, LinkFirmware: s.LinkFirmware, LinkFirmwareStatus: s.LinkFirmwareStatus,
		EditConfig: h.EditConfig, Telegram: s.Telegram,
		Bus: s.Commands, Caller: httpserver.LocalCaller, Controller: lc,
		OnSocket:      func(ctx context.Context) context.Context { return server.WithSocket(ctx, lc) },
		RecordTraffic: s.RecordTraffic,
		Agents:        func() []model.Agent { return s.DeckModel().Snapshot().Agents },
		Session: func(id string) (string, bool, bool) {
			e, ok := s.Store.Get(id)
			if !ok {
				return "", false, false
			}
			return e.SessionID, e.Sim, true
		},
		LoginCode: h.logins.Issue,
		EndWebSessions: func() (int, error) {
			if s.WebSessions == nil {
				return 0, nil
			}
			return s.WebSessions.EndAll()
		}}
}

// DeviceHandler serves the API to paired devices (httpserver.Device): the
// TLS layer has already checked the certificate (TLSConfig), the device's
// scope gates each request, and a connection without a certificate may
// only pair.
func (h *Handlers) DeviceHandler() http.Handler {
	s := h.Server
	pair := device.Pair(device.Pairing{Pair: func(code, csr string) (devicesvc.Paired, error) { return s.DeviceService().Pair(code, csr) },
		CA: func() []byte { return s.CA.PEM }})
	return httpserver.Device(h.api(), pair, func() httpserver.DeviceDeps {
		return httpserver.DeviceDeps{Devices: s.Devices, Need: s.Need, Refused: s.AuditRefused, Node: s.ServeNode,
			Link: s.DeviceLink, Firmware: s.DeviceFirmware, Audited: h.audited}
	})
}

// TLSConfig is the network listener's (httpserver.TLSConfig): TLS 1.3, a
// client certificate optional at the handshake, and refused there when it
// belongs to no active device.
func (h *Handlers) TLSConfig(cert tls.Certificate) *tls.Config {
	s := h.Server
	return httpserver.TLSConfig(cert, s.CA, func() *devices.Registry { return s.Devices })
}
