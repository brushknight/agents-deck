// Package admin is the management API, /admin/v1: what the Settings page,
// the tray app and the CLI use to run this computer's deck (settings, boards,
// USB ports and flashing, updates, diagnostics).
//
// It is served on the unix socket and on the loopback dashboard behind its
// login, and never on the network listener: no board or phone can reach it,
// whatever its scope. Boards never manage the computer, so these calls have
// no Deck Link counterpart (docs/protocol.md, "Management API").
package admin

import (
	"context"
	"encoding/json"
	"errors"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bridges"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/cpumeter"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	settingssvc "github.com/brushknight/agents-deck/backend/internal/application/services/settings"
	updatesvc "github.com/brushknight/agents-deck/backend/internal/application/services/update"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/autostart"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
)

// Admin serves /admin/v1. Fields left nil turn their part off with a clear
// answer, so the page can say what this service can't do.
type Admin struct {
	cacheOnce sync.Once // number settings kept in memory (cached.go)
	cache     *cachedSettings

	Version  string    // this service's version
	Platform string    // GOOS/GOARCH
	Install  string    // update.InstallKind
	Started  time.Time // when the service started
	Demo     bool      // serve --demo: pretend ports, boards and releases

	Store *store.Store
	// Deck is the state the screens show (readmodel/deck), which the
	// agent counts, a project's day and the diagnostics read. nil: the
	// store's agents with no other source.
	Deck    *deck.Model
	Devices *devices.Registry
	Config  string // config.json
	DataDir string // the service's data folder
	LogFile string // the service's log

	// Deck Link: boards connected now, the registered ports' state, the
	// default Wi-Fi network and sending Wi-Fi to a board on USB.
	Links       func() []boardlink.LinkInfo
	PortStatus  func() []boardlink.PortStatus
	WifiSSID    func() string
	WifiDefault func(ssid, password string, forget bool) error
	SendWifi    func(board, ssid, password string, forget bool) (int, string)
	SendDefault func(board string) (int, string)
	// PairInfo is where a new device connects: the network listener's URL
	// and the CA fingerprint ("" when the listener is off).
	PairInfo func() (url, ca string)

	ListPorts serialports.List // serial.List
	// UsageEverySession puts the deck's status line in every Claude
	// account's settings.json, or takes it out (nil: not available here).
	UsageEverySession func(on bool) error
	// MagicChanged tells the screens the magic trick's settings changed.
	MagicChanged func()
	Flasher      flasher.Flasher
	Firmware     fwsvc.Releases
	Updater      installer.Installer
	Login        service.Manager // start at login; nil where there is none
	// Tray: the Linux tray app's autostart entry, switched with Start when I
	// log in (nil elsewhere).
	Tray *autostart.Tray
	OTA  boarddesk.OTA
	// Local takes firmware files picked on this computer for boards on
	// Wi-Fi (the Deck Link hub). nil: files go over USB only.
	Local boarddesk.LocalFirmware
	// Bluetooth: boards over Bluetooth (ble.go; the Deck Link adapter's
	// Uplinks, or the demo's).
	// nil: this computer has none.
	Bluetooth boarddesk.Bluetooth
	// CPU: how much CPU the service and its helpers use (proc.CPUMeter).
	// nil: 404.
	CPU func() cpumeter.Report
	// CPUTop: the n biggest users of the machine's CPU (proc.TopUsers), for
	// ?top=n. nil: the report says it isn't available.
	CPUTop func(n int) cpumeter.Top
	// Guard: the CPU guard (cpuguard), its state in GET /admin/v1/system
	// and its setting in /admin/v1/settings. nil: neither.
	Guard *cpuguard.Guard
	// Slower: background mode for agents while the computer is busy
	// (Slow it, Full speed). nil: neither.
	Slower *cpuguard.Slower

	// Tokens are the MCP access tokens (mcp.go); MCPURL is where MCP clients
	// connect over HTTP (http://127.0.0.1:<port>/mcp). nil: no MCP section.
	Tokens *devices.Tokens
	MCPURL string

	// NetworkOn: the network listener runs in this process (it starts or
	// stops only with the service).
	NetworkOn bool
	// ConfigProblem: config.json was broken when the service started, so it
	// runs closed; what to fix ("" when it wasn't).
	ConfigProblem string
	// TmuxQuiet: how long tmux hasn't answered the deck (the daemon's
	// TmuxQuiet), in GET /admin/v1/system. nil: not watched (a demo).
	TmuxQuiet func() time.Duration
	// HerdrMachines: the herdr machines the daemon reads, for
	// herdrMachines in GET /admin/v1/system. nil: none (a demo).
	HerdrMachines func() []deckfacts.HerdrMachine
	// Clocks: the other machines' clocks against this one's (the node
	// manager's ClockSkews), for clockProblem in GET /admin/v1/system.
	// nil: no workspace (a demo).
	Clocks func() deckfacts.ClockFacts
	// WorkspaceFacts: what can keep the machines of this workspace stuck (the
	// node manager's WorkspaceFacts), for workspaceProblems in GET
	// /admin/v1/system. nil: no workspace (a demo).
	WorkspaceFacts func() deckfacts.WorkspaceFacts
	// Open shows a folder in the file manager (proc.Open).
	Open func(path string) error
	// Restarter restarts agents on their own conversation (restart.go); nil:
	// not available.
	Restarter controller.RestartLog
	// RestartOn restarts another machine's agent (<id>@<tag>) there, over
	// the node link (server.RestartOn); nil: none.
	RestartOn func() agentsvc.RestartOn
	// Moves hands agents over between machines (server.Moves); nil: none.
	Moves func() *agentsvc.Moves

	// Views opens and reads this machine's views of other machines of the
	// workspace (view.go; the node manager). nil, or a nil answer: no
	// workspace.
	Views func() Viewer

	// Telegram is the Telegram bridges behind /admin/v1/telegram (the same
	// calls as /local/telegram on the unix socket; telegram.Service). nil:
	// no bridges (a demo).
	Telegram bridges.Bridges
	// CLIDir is where "install the agentctl command" puts its link
	// (~/.local/bin); Exe is the agentctl it links to.
	CLIDir, Exe string
	// FirstCheck is how long after start the first update check runs
	// (default 2 minutes); CheckEvery is the time between checks (a day).
	FirstCheck, CheckEvery time.Duration

	// Starter starts agents in a project's folder (the live daemon); nil:
	// projects can be kept but not started (demo mode).
	Starter projectsvc.Starter
	// ProjectStore keeps the project list on the workspace's shared feed
	// (services/records); nil: in projects.json in DataDir (a demo, or a
	// deck whose feed couldn't be opened). Set before the first read.
	ProjectStore repository.ProjectRepository
	// Workspace keeps the workspace settings on the shared feed; nil:
	// config.json keeps them.
	Workspace settingssvc.Workspace
	// Placement keeps where new agents start (on the shared feed); nil:
	// no workspace. Machines names its machines, this one first.
	Placement settingssvc.Placement
	Machines  func() []string
	// FeedProblem: the shared feed can't be opened after the records went
	// onto it (feedProblem in GET /admin/v1/system). The project list is
	// then read from projects.json, and every change to it refused.
	FeedProblem string
	// FolderProblem words this machine's project folders the list leaves
	// out (records.Projects.Unusable), for folderProblem in GET
	// /admin/v1/system; nil: none are.
	FolderProblem func() string
	// Prompts is the bus agents' prompts go in on (server.Commands): a
	// project start's first prompt goes in there, as POST
	// /v1/agents/{id}/prompt with "mode": "queue". nil: none is sent.
	Prompts func() *bus.Bus

	// Caller is who sent a request, as the listener that took it checked it
	// (server.Checked). nil: nobody, so every query is refused.
	Caller func(r *http.Request) access.Caller
	// Audit gets a line for every query the bus refuses (nil: none), and
	// for every command a listener didn't write one for already.
	Audit *devices.Audit
	// Audited says someone up the stack writes the audit line of the call
	// ctx belongs to (server.Audited: the listeners, for every call that
	// changes something), so the bus doesn't write a second one. nil:
	// nobody does, and the bus writes every line.
	Audited func(ctx context.Context) bool

	busOnce  sync.Once
	bus      *bus.Bus // the queries and commands (diagnostics.go, firmware.go, ble.go)
	fwOnce   sync.Once
	fw       *fwsvc.Service   // board firmware: the jobs and the catalogue (firmware.go)
	cat      *fwsvc.Catalogue // the release catalogue in hand
	projects projectStore
	index    projectIndex // which project each agent is in (projectmatch.go)
	jobs     jobBook
	tgMu     sync.Mutex
	tgSubs   map[chan struct{}]bool // telegram_events.go
	bg       sync.WaitGroup         // background work started by a request (Wait: tests)
	updOnce  sync.Once
	upd      *updatesvc.Service // the update page and the daily check (updates.go)
	deskOnce sync.Once
	desk     *boarddesk.Desk // the boards and USB ports pages (boards.go)
}

// Handler serves /admin/v1/… . The caller has already decided who may reach
// it: the unix socket, or the dashboard's session cookie.
func (a *Admin) Handler() http.Handler {
	a.jobs.book()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/v1/system", a.system)
	if a.Telegram != nil {
		mux.HandleFunc("GET /admin/v1/telegram", a.telegramList)
		mux.HandleFunc("POST /admin/v1/telegram", a.telegramChange)
	}
	mux.HandleFunc("GET /admin/v1/settings", a.getSettings)
	mux.HandleFunc("PATCH /admin/v1/settings", a.patchSettings)
	mux.HandleFunc("POST /admin/v1/restart", a.restart)
	mux.HandleFunc("POST /admin/v1/cli", a.cli)
	mux.HandleFunc("POST /admin/v1/open-data-folder", a.openData)

	mux.HandleFunc("GET /admin/v1/agents", a.agents)
	mux.HandleFunc("POST /admin/v1/agents/{id}/restart", a.restartAgent)
	mux.HandleFunc("POST /admin/v1/agents/{id}/handover", a.handover)
	mux.HandleFunc("GET /admin/v1/handovers", a.handovers)
	mux.HandleFunc("GET /admin/v1/agents/{id}/restart", a.restartStatus)
	mux.HandleFunc("POST /admin/v1/agents/restart-idle", a.restartIdle)
	mux.HandleFunc("POST /admin/v1/accounts/{name}/color", a.accountColor)
	mux.HandleFunc("POST /admin/v1/accounts/{name}/default", a.accountDefault)
	mux.HandleFunc("GET /admin/v1/projects", a.projectsList)
	mux.HandleFunc("POST /admin/v1/projects", a.projectsAdd)
	mux.HandleFunc("POST /admin/v1/projects/{name}/{action}", a.projectAction)
	mux.HandleFunc("GET /admin/v1/projects/{name}/today", a.projectToday)

	mux.HandleFunc("GET /admin/v1/devices", a.listDevices)
	mux.HandleFunc("POST /admin/v1/devices/{id}/{action}", a.deviceAction)
	mux.HandleFunc("POST /admin/v1/devices/{id}/firmware-file", a.firmwareFile)
	mux.HandleFunc("POST /admin/v1/devices/{id}/install-file", a.installFile)
	mux.HandleFunc("POST /admin/v1/pair", a.pair)

	mux.HandleFunc("GET /admin/v1/ports", a.listPorts)
	mux.HandleFunc("POST /admin/v1/ports/{id}/{action}", a.portAction)
	mux.HandleFunc("POST /admin/v1/ports/{id}/firmware-file", a.portFirmwareFile)
	mux.HandleFunc("POST /admin/v1/ports/{id}/install-file", a.portInstallFile)

	mux.HandleFunc("GET /admin/v1/bluetooth", a.bluetoothStatus)
	mux.HandleFunc("POST /admin/v1/bluetooth/scan", a.bluetoothScan)
	mux.HandleFunc("GET /admin/v1/bluetooth/boards", a.bluetoothBoards)
	mux.HandleFunc("POST /admin/v1/bluetooth/boards/{id}/add", a.bluetoothAdd)

	mux.HandleFunc("GET /admin/v1/firmware", a.firmwareCatalog)
	mux.HandleFunc("GET /admin/v1/firmware/builds", a.listBuilds)
	mux.HandleFunc("POST /admin/v1/firmware/builds", a.addBuild)
	mux.HandleFunc("DELETE /admin/v1/firmware/builds/{board}/{version}", a.removeBuild)
	mux.HandleFunc("GET /admin/v1/jobs", a.listJobs)
	mux.HandleFunc("GET /admin/v1/jobs/{id}", a.getJob)
	mux.HandleFunc("POST /admin/v1/jobs/{id}/cancel", a.cancelJob)
	mux.HandleFunc("GET /admin/v1/events", a.events)

	mux.HandleFunc("GET /admin/v1/update", a.updateState)
	mux.HandleFunc("POST /admin/v1/update/check", a.updateCheck)
	mux.HandleFunc("POST /admin/v1/update/apply", a.updateApply)

	mux.HandleFunc("GET /admin/v1/mcp", a.mcpInfo)
	mux.HandleFunc("POST /admin/v1/mcp/tokens", a.mcpCreate)
	mux.HandleFunc("POST /admin/v1/mcp/tokens/{name}/{action}", a.mcpAction)

	mux.HandleFunc("POST /admin/v1/machines/{name}/view", a.viewOpen)
	mux.HandleFunc("GET /admin/v1/machines/{name}/view/{what}", a.viewRead)
	mux.HandleFunc("POST /admin/v1/machines/{name}/view/leave", a.viewLeave)

	mux.HandleFunc("GET /admin/v1/diagnostics", a.diagnostics)
	mux.HandleFunc("GET /admin/v1/cpu", a.cpu)
	mux.HandleFunc("POST /admin/v1/cpu/release", a.cpuRelease)
	mux.HandleFunc("POST /admin/v1/cpu/slow/{id}", a.cpuSlow(true))
	mux.HandleFunc("POST /admin/v1/cpu/full-speed/{id}", a.cpuSlow(false))
	mux.HandleFunc("/admin/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "no such call: see docs/protocol.md, Management API")
	})
	return mux
}

// ---- helpers ------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// readBody decodes an optional JSON body (empty is fine).
func readBody(r *http.Request, max int64, v any) error { return readJSON(r.Body, max, v) }

// readJSON decodes an optional JSON body from body (empty is fine).
func readJSON(body io.Reader, max int64, v any) error {
	b, err := io.ReadAll(io.LimitReader(body, max))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("the body is not valid JSON")
	}
	return nil
}

// background runs fn after the request that started it, counted so Wait can
// tell when it has finished.
func (a *Admin) background(fn func()) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		fn()
	}()
}

// Wait waits for background work started by requests (the firmware catalog,
// an update check's download). Tests call it before their folders go.
func (a *Admin) Wait() { a.bg.Wait() }

// state is the deck's state, as the screens show it.
func (a *Admin) state() model.State {
	if a.Deck != nil {
		return a.Deck.Snapshot()
	}
	return deck.New(a.Store).Snapshot()
}
