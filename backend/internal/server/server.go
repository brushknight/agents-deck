// Package server builds what the three listeners serve (the listeners,
// TLS, the device certificate check and the cookie session are in
// infrastructure/httpserver): the unix socket for hooks, the CLI and the
// menu bar app; the dashboard on 127.0.0.1; and the network listener for
// paired devices. MCP, Deck Link's commands and the calls between
// machines are still here.
package server

import (
	"context"
	"io/fs"
	"net/http"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/node"
	"github.com/brushknight/agents-deck/backend/internal/pki"
	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// The ports the daemon and the demo implement live in
// application/ports/controller; these names stay until the handlers move.
type (
	Controller          = controller.Controller
	Prompter            = controller.Prompter
	CleanPrompter       = controller.CleanPrompter
	Typer               = controller.Typer
	Hatcher             = controller.Hatcher
	Restorer            = controller.Restorer
	Handoffer           = controller.Handoffer
	Watcher             = controller.Watcher
	LocalController     = controller.LocalController
	StatusLiner         = controller.StatusLiner
	CreateOpts          = controller.CreateOpts
	Starter             = controller.Starter
	Restarter           = controller.Restarter
	ProjectBook         = controller.ProjectBook
	ProjectStartOpts    = controller.ProjectStartOpts
	ProjectStartedAgent = controller.ProjectStartedAgent
	ProjectInfo         = controller.ProjectInfo
	ProjectChange       = controller.ProjectChange
)

// AgentIDEnv is controller.AgentIDEnv.
const AgentIDEnv = controller.AgentIDEnv

// Typed errors map to HTTP statuses. They live in application/apperrors
// (the agent rules' in domain/agent); these names stay until the handlers
// move.
var (
	ErrNotFound    = apperrors.ErrAgentNotFound
	ErrStalePrompt = apperrors.ErrStalePrompt
	ErrBadKey      = apperrors.ErrBadKey
	// Sending a prompt (POST /v1/agents/{id}/prompt).
	ErrBusy     = apperrors.ErrAgentBusy
	ErrAsking   = apperrors.ErrAgentAsking
	ErrStarting = apperrors.ErrAgentStarting
	ErrExited   = apperrors.ErrAgentExited
	// ErrReadOnly: the session can't be typed into from the deck (it runs
	// in another terminal or app). Errors that wrap it answer 422.
	ErrReadOnly = apperrors.ErrReadOnly
)

type Server struct {
	Store *store.Store
	// Deck is the deck's read model: the state every screen and transport
	// reads, as each caller may see it (readmodel/deck). nil: one on Store,
	// with no other source, built when first read (tests).
	Deck       *readdeck.Model
	Ctl        Controller
	Static     fs.FS
	WebSession string
	LocalAddr  string // e.g. 127.0.0.1:7340
	// Hats holds the per-folder hat overrides (nil: hats can't be changed).
	Hats *hats.Book
	// Pets hatches the agents' eggs that are ready (nil: Agent pets isn't
	// available, as in tests).
	Pets Hatcher
	// Devices and CA: paired devices and the authority that signs their
	// certificates (nil: no network listener). Audit records their actions.
	Devices *devices.Registry
	CA      *pki.CA
	Audit   *devices.Audit
	// Tokens are the MCP access tokens (mcp.go): POST /mcp on the loopback
	// listener and POST /local/mcp on the unix socket need one. nil: MCP off.
	Tokens *devices.Tokens
	// Node is this machine's side of a multi-node workspace (internal/node):
	// /node/v1 on the device listener, /local/machines on the unix socket.
	// nil: no workspace (no network listener).
	Node *node.Manager
	// Queue holds prompts sent with "mode": "queue" until their agent is
	// idle (queue.go; RunQueue types them in). nil: queueing is off.
	Queue *queue.Queue
	// Projects is the project list MCP's project tools change (the admin
	// service; nil: no project tools).
	Projects ProjectBook
	// Traffic keeps who sent calls to which agents, in memory (traffic.go):
	// the agent map's comets. nil: none kept.
	Traffic *traffic.Log
	// Links holds the links between agents (links.json): the agent map's
	// lines. nil: none kept, and changing them is refused.
	Links *links.Book
	// Positions keeps where each agent's tile sits on the agent map
	// (positions.json). nil: tiles have no saved spots, and PUT
	// /v1/map/positions is refused.
	Positions *agentmap.Positions
	// The links, the positions, the traffic and the node tell the deck's
	// notifier (Notifier) of their changes from its first call on.

	// Guard holds what can wait while the computer is busy (cpuguard):
	// queued prompts. Starting agents is never held. nil: nothing is held.
	Guard Holder
	// Telegram answers agentctl telegram on the unix socket only
	// (/local/telegram, telegram.Service). nil: no bridge.
	Telegram http.Handler
	// DeviceURL is how devices reach the network listener (https://host:port).
	DeviceURL string
	// ServerFingerprint is the network listener's certificate SHA-256.
	ServerFingerprint string
	// DeviceHosts and DevicePort are where boards reach the network listener
	// over Wi-Fi: the Mac's .local name first, then its LAN addresses.
	DeviceHosts []string
	DevicePort  int
	// DeviceLink serves GET /v1/link on the network listener: a paired
	// board's Deck Link session over TLS (link.DeviceUpgradeHandler).
	DeviceLink func(w http.ResponseWriter, r *http.Request, d devices.Device)
	// DeviceFirmware serves GET /v1/firmware/{board}/{version} on the network
	// listener: the app image a board on Wi-Fi was offered
	// (link.FirmwareHandler, which checks and audits it).
	DeviceFirmware func(w http.ResponseWriter, r *http.Request, d devices.Device)
	// LinkFirmware offers a board on Wi-Fi an image file (POST
	// /local/link/firmware, httpserver/local); LinkFirmwareStatus is its GET.
	LinkFirmware       func(device, board, version, file string) (int, string)
	LinkFirmwareStatus func() any
	// LinkWifi sends Wi-Fi credentials to a board connected over USB serial
	// (POST /local/link/wifi); it returns the board's answer.
	LinkWifi func(device, ssid, password string, forget bool) (int, string)
	// LinkWifiDefault sets (or, with forget, clears) the default network that
	// boards plugged in over USB get by themselves (POST
	// /local/link/wifi-default); LinkWifiUseDefault sends it to a board on USB
	// now (POST /local/link/wifi with "useDefault").
	LinkWifiDefault    func(ssid, password string, forget bool) error
	LinkWifiUseDefault func(device string) (int, string)
	// LinkUpgrade turns POST /local/link into a Deck Link stream (a board
	// without hardware: agentctl link sim); LinkStatus is GET /local/link:
	// {"ports": serial ports, "boards": connected boards on either transport}.
	LinkUpgrade http.HandlerFunc
	LinkStatus  func() any
	// EditConfig makes one edit of config.json the CLI sends while the
	// service runs (POST /local/config: agentctl set, link add and rm,
	// account add, default and rm), so the service stays its one writer.
	// It answers a line to show. nil: not served.
	EditConfig func(ConfigEdit) (string, error)
	// Admin serves the management API, /admin/v1 (internal/admin): on the
	// unix socket and on the loopback dashboard behind its session, never on
	// the network listener. nil: not served.
	Admin  http.Handler
	logins loginCodes // the dashboard's one-time login codes
	// nodeWired: WireNode has run (serve calls it before anything starts).
	nodeWired bool
	held      stash    // the magic trick: what the receiver holds (stash.go)
	queue     delivery // typing queued prompts in (queue.go)
	busOnce   sync.Once
	bus       *bus.Bus // the commands (commands.go)
	deckOnce  sync.Once
	toldOnce  sync.Once
}

// Notifier is the deck's one notifier: the store's, whose deck topic ticks
// on every change to an agent. On the first call it has the links, the
// positions, the traffic and the node publish there too (map.links,
// map.spots, traffic, machines), so set those first: serve calls it when
// they are wired. WireNode has the node publish there too, for a node set
// after that.
func (s *Server) Notifier() notifier.Notifier {
	n := s.Store.Notifier()
	s.toldOnce.Do(func() {
		if s.Links != nil {
			s.Links.OnChange(notifier.Tell(n, notifier.MapLinks))
		}
		if s.Positions != nil {
			s.Positions.OnChange(notifier.Tell(n, notifier.MapSpots))
		}
		if s.Traffic != nil {
			s.Traffic.OnAdd(notifier.Sender(n, notifier.Traffic))
		}
		if s.Node != nil {
			s.tellMachines() // WireNode does too, for a node set later
		}
	})
	return n
}

// DeckModel is the deck's read model, with the magic trick's state the
// server keeps (heldStash) as its Magic source. It sets that source on the
// first call, so a model belongs to one server: two servers sharing one
// (tests only) would both show the first one's trick.
func (s *Server) DeckModel() *readdeck.Model {
	s.deckOnce.Do(func() {
		if s.Deck == nil {
			s.Deck = readdeck.New(s.Store)
		}
		if s.Deck.Magic == nil {
			s.Deck.Magic = heldStash{s}
		}
	})
	return s.Deck
}

// sessionCookie is the dashboard's session cookie.
const sessionCookie = httpserver.SessionCookie

// ---- shared API --------------------------------------------------------

// The words a route answers a body it can't take with: the API's handlers
// (infrastructure/httpserver) and Deck Link's commands (board_calls.go)
// both say them. These names stay until the other transports move.
const (
	badJSON           = httpapi.BadJSON
	modeHelp          = httpapi.ModeHelp
	interruptModeHelp = httpapi.InterruptModeHelp
	orderBodyHelp     = httpapi.OrderBodyHelp
	moveBodyHelp      = httpapi.MoveBodyHelp
	attentionBodyHelp = httpapi.AttentionBodyHelp
	folderHatBodyHelp = httpapi.FolderHatBodyHelp
	agentHatBodyHelp  = httpapi.AgentHatBodyHelp
	handoffBodyHelp   = httpapi.HandoffBodyHelp
	restoreBodyHelp   = httpapi.RestoreBodyHelp
	restoreBodyMax    = httpapi.RestoreBodyMax
	promptBodyHelp    = httpapi.PromptBodyHelp
	projectBodyHelp   = httpapi.ProjectBodyHelp
	stashBodyHelp     = httpapi.StashBodyHelp
	stashTooMany      = httpapi.StashTooMany
	magicBodyHelp     = httpapi.MagicBodyHelp
)

func (s *Server) api() http.Handler {
	// Another machine's agent (<id>@<tag>, multi-node): its calls go to that
	// machine (nodes.go, forwardCall). The caller's own scope was checked already.
	return httpserver.Forwarding(s.apiRoutes(), httpserver.Remote{Agent: s.remoteAgent, MayEdit: s.remoteEdit, Forward: s.forwardCall})
}

// apiRoutes are the API's routes, every one for this machine: nothing
// here sends a call on to another machine. The handlers are the HTTP
// adapter's (infrastructure/httpserver), the event stream among them.
func (s *Server) apiRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	httpserver.Routes(mux, httpserver.Deps{Bus: s.commands, KeepsPositions: func() bool { return s.Positions != nil },
		Notifier: s.Notifier, Topics: s.topics})
	return mux
}

// topics are the deck's notifier topics that have a source now: the event
// stream listens to those.
func (s *Server) topics() httpserver.Topics {
	return httpserver.Topics{Machines: s.Node != nil, Traffic: s.Traffic != nil, Links: s.Links != nil, Positions: s.Positions != nil}
}

// machinesBody is GET /v1/machines's answer: the workspace's machines.
func (s *Server) machinesBody() map[string]any {
	ms := []node.State{}
	if s.Node != nil {
		ms = s.Node.States()
	}
	return map[string]any{"machines": ms}
}

// AccountInfo is one row of GET /v1/accounts.
type AccountInfo = httpapi.AccountInfo

// ---- local listener (loopback, web UI) ----------------------------------

// LocalHandler is the loopback dashboard (httpserver.Dashboard).
func (s *Server) LocalHandler() http.Handler {
	return httpserver.Dashboard(s.api(), func() httpserver.DashboardDeps {
		return httpserver.DashboardDeps{Addr: s.LocalAddr, Session: s.WebSession, Logins: &s.logins.Logins, Static: s.Static,
			Admin: s.Admin, MCP: s.serveMCP, Audited: s.audited}
	})
}

// SafeNext is httpserver.SafeNext.
func SafeNext(next string) string { return httpserver.SafeNext(next) }

// ServeLocal serves the loopback dashboard until it fails or ctx ends.
func ServeLocal(ctx context.Context, addr string, h http.Handler) error {
	return httpserver.ServeLocal(ctx, addr, h)
}

// ---- unix socket (hooks, CLI) --------------------------------------------

// UnixHandler serves the unix socket (httpserver.Socket): the API and the
// management API as this computer, the CLI's own calls, and the hooks. A
// hook's event and a start from the CLI go on the bus to lc, this
// handler's own controller.
func (s *Server) UnixHandler(lc LocalController) http.Handler {
	return httpserver.Socket(s.api(), func() httpserver.LocalDeps { return s.localDeps(lc) },
		httpserver.SocketDeps{Admin: s.Admin, MCP: s.serveMCP, Audited: s.audited, Version: func() string {
			if s.Store != nil {
				return s.Store.Version
			}
			return ""
		}})
}

type socketKey struct{}

// withSocket notes lc, the controller of the unix socket that took a
// command, for the command's service (socketOf).
func withSocket(ctx context.Context, lc LocalController) context.Context {
	return context.WithValue(ctx, socketKey{}, lc)
}

// socketOf is the controller of the unix socket that took the command ctx
// belongs to, or nil.
func socketOf(ctx context.Context) LocalController {
	lc, _ := ctx.Value(socketKey{}).(LocalController)
	return lc
}

// localDeps is what the unix socket's own routes (/local) need, now; lc is
// the socket's controller.
func (s *Server) localDeps(lc LocalController) httpserver.LocalDeps {
	return httpserver.LocalDeps{Devices: s.Devices, CA: s.CA, Audit: s.Audit, DeviceService: s.devices,
		DeviceURL: s.DeviceURL, ServerFingerprint: s.ServerFingerprint, Node: s.Node,
		LinkUpgrade: s.LinkUpgrade, LinkStatus: s.LinkStatus, LinkWifi: s.LinkWifi, LinkWifiDefault: s.LinkWifiDefault,
		LinkWifiUseDefault: s.LinkWifiUseDefault, LinkFirmware: s.LinkFirmware, LinkFirmwareStatus: s.LinkFirmwareStatus,
		EditConfig: s.EditConfig, Telegram: s.Telegram,
		Bus: s.commands, Caller: localCaller, Controller: lc,
		OnSocket:      func(ctx context.Context) context.Context { return withSocket(ctx, lc) },
		RecordTraffic: s.recordTraffic,
		Agents:        func() []model.Agent { return s.DeckModel().Snapshot().Agents },
		Session: func(id string) (string, bool, bool) {
			e, ok := s.Store.Get(id)
			if !ok {
				return "", false, false
			}
			return e.SessionID, e.Sim, true
		},
		LoginCode: s.logins.issue}
}

// VersionHeader carries the service's version on every answer over the
// socket, so agentctl can say when it and the service differ.
const VersionHeader = httpserver.VersionHeader

// ServeUnix serves the unix socket at path until it fails or ctx ends.
func ServeUnix(ctx context.Context, path string, h http.Handler) error {
	return httpserver.ServeUnix(ctx, path, h)
}
