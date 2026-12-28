// Package local holds the unix socket's own routes, /local: what agentctl
// and the menu bar app ask of the service on this computer only (devices,
// machines, Deck Link boards, config edits, starting and resuming agents,
// a login code for the dashboard, the Telegram bridge). The network
// listener and the dashboard never serve them.
//
// Socket is the socket's handler: these routes, the hooks, and the routes
// it shares with the other listeners (/v1, /admin/v1). The socket's file
// and its permissions are httpserver.ServeUnix's.
package local

import (
	"context"
	"errors"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// Deps is what the routes need from the service. Mount asks for it on
// every request, so a part set later is seen; a nil part turns its routes
// off as each route says.
type Deps struct {
	// Devices, CA and Audit: the paired devices, the authority that signs
	// their certificates and the audit log (nil: no network listener).
	Devices *devices.Registry
	CA      *pki.CA
	Audit   *devices.Audit
	// DeviceService pairs, provisions and changes devices.
	DeviceService func() *devicesvc.Service
	// DeviceURL is how devices reach the network listener; ServerFingerprint
	// its certificate's SHA-256.
	DeviceURL, ServerFingerprint string

	// Node is this machine's side of a workspace (nil: none).
	Node *node.Manager

	// Deck Link: a stream for a board without hardware (LinkUpgrade), the
	// ports and boards (LinkStatus), Wi-Fi for a board on USB and the
	// default network, and firmware for a board on Wi-Fi. nil: off.
	LinkUpgrade        http.HandlerFunc
	LinkStatus         func() any
	LinkWifi           func(device, ssid, password string, forget bool) (int, string)
	LinkWifiDefault    func(ssid, password string, forget bool) error
	LinkWifiUseDefault func(device string) (int, string)
	LinkFirmware       func(device, board, version, file string) (int, string)
	LinkFirmwareStatus func() any

	// EditConfig makes one edit of config.json (nil: not served).
	EditConfig func(ConfigEdit) (string, error)
	// Telegram answers agentctl telegram (nil: not served).
	Telegram http.Handler

	// Bus takes a start from the CLI, from Caller (this computer); Controller
	// is this socket's own controller, and OnSocket notes it on a command's
	// context.
	Bus        func() *bus.Bus
	Caller     access.Caller
	Controller controller.LocalController
	OnSocket   func(context.Context) context.Context
	// RecordTraffic records a call from who to an agent (the agent map's
	// comets).
	RecordTraffic func(who, to string)
	// Agents are the deck's own agents now; Session is one's session id,
	// and whether it is a simulated one.
	Agents  func() []model.Agent
	Session func(id string) (sessionID string, sim bool, ok bool)
	// LoginCode is a new one-time code for the dashboard's login link.
	LoginCode func() string
	// EndWebSessions ends every dashboard session, and says how many.
	EndWebSessions func() (int, error)
}

// Mount puts the /local routes on mux. Telegram, config edits and the Deck
// Link stream are on it only when the service has them now.
func Mount(mux *http.ServeMux, deps func() Deps) {
	now := deps()
	devicesRoutes(mux, deps)
	MachinesRoutes(mux, deps, "/local")
	attachRoutes(mux, deps)
	if now.LinkUpgrade != nil {
		mux.HandleFunc("POST /local/link", now.LinkUpgrade)
	}
	if now.Telegram != nil {
		mux.Handle("/local/telegram", now.Telegram)
	}
	if now.EditConfig != nil {
		mux.HandleFunc("POST /local/config", func(w http.ResponseWriter, r *http.Request) { editConfig(deps(), w, r) })
	}
	linkRoutes(mux, deps)
	agentsRoutes(mux, deps)
}

// SocketErr answers a hook or a start from the CLI that failed: the bus's
// own refusals and failures as the API words them, anything the
// controller said as 400 with its words, as these routes always have.
func SocketErr(w http.ResponseWriter, err error) {
	var refused *bus.RefusedError
	if errors.As(err, &refused) || errors.Is(err, bus.ErrNoHandler) || errors.Is(err, bus.ErrPanic) {
		httpapi.Act(w, err)
		return
	}
	httpapi.WriteError(w, http.StatusBadRequest, err.Error())
}
