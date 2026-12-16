// Package server exposes protocol v1 on three listeners:
//   - unix socket: hooks, CLI and the menu bar app (trusted by filesystem permissions)
//   - 127.0.0.1:7340: web UI + API, cookie session from a one-time login code
//   - network :7341: TLS 1.3 with a client certificate per paired device
//     (devices.go), signed by the deck's own CA
package server

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"

	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionevent"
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
	logins loginCodes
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

const sessionCookie = "agentsterm_session"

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

func (s *Server) LocalHandler() http.Handler {
	alt := strings.Replace(s.LocalAddr, "127.0.0.1", "localhost", 1)
	return s.webHandler(func(r *http.Request) bool {
		return r.Host == s.LocalAddr || r.Host == alt
	}, func(w http.ResponseWriter, r *http.Request) bool {
		// The session cookie belongs to 127.0.0.1; send localhost visitors there
		// so a bookmark on either name works.
		if strings.HasPrefix(r.Host, "localhost") && r.Method == http.MethodGet && !isAPI(r.URL.Path) {
			http.Redirect(w, r, "http://"+s.LocalAddr+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return true
		}
		return false
	})
}

// webHandler is the web UI + cookie-authenticated API behind a host check
// (DNS-rebinding guard) and a same-origin check for writes.
func (s *Server) webHandler(hostOK func(*http.Request) bool, pre func(http.ResponseWriter, *http.Request) bool) http.Handler {
	routes := s.api()
	static := http.FileServerFS(s.Static)
	return secureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostOK(r) {
			httpapi.WriteError(w, http.StatusMisdirectedRequest, "bad host")
			return
		}
		if r.URL.Path == "/mcp" {
			// MCP clients send a token, not the session cookie. A browser page
			// on another site can't use it: its Origin is refused.
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				httpapi.WriteError(w, http.StatusForbidden, "bad origin")
				return
			}
			s.serveMCP(w, r)
			return
		}
		if pre != nil && pre(w, r) {
			return
		}
		if r.URL.Path == "/login" {
			if s.logins.redeem(r.URL.Query().Get("code")) {
				http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: s.WebSession, Path: "/",
					HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600})
				http.Redirect(w, r, SafeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
				return
			}
			httpapi.WriteError(w, http.StatusUnauthorized, "login link expired — run `agentctl web` again")
			return
		}
		if !isAPI(r.URL.Path) {
			switch r.URL.Path {
			case "/fixture.json":
				http.NotFound(w, r) // dev-only file never served by the daemon
				return
			case "/", "/settings", "/settings/": // one app: the deck (Home) and its settings
				http.ServeFileFS(w, r, s.Static, "settings.html")
				return
			}
			static.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil || !equal(c.Value, s.WebSession) {
			httpapi.WriteError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("Origin") != "http://"+r.Host {
			httpapi.WriteError(w, http.StatusForbidden, "bad origin")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/admin/") {
			if s.Admin == nil {
				httpapi.WriteError(w, http.StatusNotFound, "this service has no management API")
				return
			}
			s.audited(webCaller, s.Admin).ServeHTTP(w, r)
			return
		}
		s.audited(webCaller, routes).ServeHTTP(w, r)
	}))
}

// isAPI: the paths behind the session cookie (everything else is the
// dashboard's static files).
func isAPI(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/admin/")
}

// SafeNext is where /login sends you after it set the session: next when it
// is a path on this dashboard ("/settings"), else "/". Anything that could
// leave the dashboard (another host, a scheme, "//", backslashes, control
// characters) is refused.
func SafeNext(next string) string {
	if next == "" || len(next) > 512 || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") ||
		strings.ContainsAny(next, "\\") {
		return "/"
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") ||
		strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	return next
}

// ServeLocal serves the loopback dashboard until it fails or ctx ends.
func ServeLocal(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	return serveUntil(ctx, srv, srv.ListenAndServe)
}

// serveUntil runs serve until it fails or ctx ends. Then srv shuts down:
// it stops taking connections, and requests under way (their contexts end
// with ctx, so streams close) get up to shutdownWait to finish.
func serveUntil(ctx context.Context, srv *http.Server, serve func() error) error {
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	errc := make(chan error, 1)
	go func() { errc <- serve() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close() // still busy: cut what's left
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// shutdownWait is how long a stop waits for requests under way.
const shutdownWait = 5 * time.Second

// ---- unix socket (hooks, CLI) --------------------------------------------

// UnixHandler serves the unix socket: the API and the management API as
// this computer, the CLI's own calls, and the hooks. A hook's event and a
// start from the CLI go on the bus to lc, this handler's own controller.
func (s *Server) UnixHandler(lc LocalController) http.Handler {
	routes := s.api()
	mux := http.NewServeMux()
	mux.Handle("/v1/", onThisComputer(s.audited(localCaller, routes)))
	if s.Admin != nil {
		mux.Handle("/admin/v1/", s.audited(localCaller, s.Admin))
	}
	httpserver.LocalRoutes(mux, func() httpserver.LocalDeps { return s.localDeps(lc) })
	mux.HandleFunc("/local/mcp", s.serveMCP) // agentctl mcp (stdio): still needs a token
	mux.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		_, err := bus.Send[sessionevent.SessionEventCommand, agentsvc.Unaudited](withSocket(r.Context(), lc), s.commands(),
			sessionevent.SessionEventCommand{AgentID: r.URL.Query().Get("agent"), Body: body, Caller: localCaller})
		if err != nil {
			s.socketErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /statusline", func(w http.ResponseWriter, r *http.Request) {
		sl, ok := lc.(StatusLiner)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err := sl.StatusLine(r.URL.Query().Get("dir"), body); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Store != nil && s.Store.Version != "" {
			w.Header().Set(VersionHeader, s.Store.Version)
		}
		mux.ServeHTTP(w, r)
	})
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

// socketErr answers a hook or a start from the CLI that failed
// (httpserver.SocketErr).
func (s *Server) socketErr(w http.ResponseWriter, err error) { httpserver.SocketErr(w, err) }

// VersionHeader carries the service's version on every answer over the
// socket, so agentctl can say when it and the service differ.
const VersionHeader = "Agents-Deck-Version"

// ServeUnix serves the unix socket at path until it fails or ctx ends.
func ServeUnix(ctx context.Context, path string, h http.Handler) error {
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := restrictSocket(path); err != nil {
		l.Close()
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	return serveUntil(ctx, srv, func() error { return srv.Serve(l) })
}

// ---- helpers --------------------------------------------------------------

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
