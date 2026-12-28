package app

// The management API (/admin/v1, internal/infrastructure/httpserver/admin) as the service runs it.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/autostart"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/flash"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/serial"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/update"
)

// AdminDeps is what the admin API needs when it is made.
type AdminDeps struct {
	Store          *store.Store
	Deck           *deck.Model
	Server         *server.Server
	Ctl            controller.Controller
	Self, LogFile  string
	Version        string
	ConfigProblem  string
	ServiceManager func() (service.Manager, error)
}

// AdminModule is the admin API (Settings), with the deck's restarts.
type AdminModule struct {
	Admin *admin.Admin
}

// NewAdminModule builds the admin API and wires restarts through it.
func NewAdminModule(d AdminDeps) *AdminModule {
	adm := newAdmin(d.Store, d.Server, d.Self, d.LogFile, d.Version, d.ServiceManager)
	adm.Deck = d.Deck
	adm.ConfigProblem = d.ConfigProblem
	if dm, ok := d.Ctl.(*daemon.Daemon); ok {
		adm.TmuxQuiet = dm.TmuxQuiet // how long tmux hasn't answered, for the status line
		adm.HerdrMachines = func() []deckfacts.HerdrMachine {
			var out []deckfacts.HerdrMachine
			for _, m := range dm.HerdrMachines() {
				out = append(out, deckfacts.HerdrMachine(m))
			}
			return out
		}
	}
	if srv := d.Server; srv != nil {
		adm.Clocks = func() deckfacts.ClockFacts { // the node manager comes later, with the CA
			if srv.Node == nil {
				return deckfacts.ClockFacts{}
			}
			return srv.Node.ClockFacts()
		}
		adm.WorkspaceFacts = func() deckfacts.WorkspaceFacts {
			if srv.Node == nil {
				return deckfacts.WorkspaceFacts{}
			}
			return srv.Node.WorkspaceFacts()
		}
		adm.Views = func() admin.Viewer { // this machine's views of other machines, for its dashboard
			if srv.Node == nil {
				return nil
			}
			return srv.Node
		}
		adm.Machines = func() []string { // a placement rule names one of them
			if srv.Node == nil {
				return nil
			}
			names := []string{srv.Node.Self()}
			for _, x := range srv.Node.List() {
				names = append(names, x.Name)
			}
			return names
		}
	}
	wireRestart(adm, d.Ctl, d.Server)
	if d.Server != nil {
		adm.Moves = d.Server.Moves // handing agents over from other machines
	}
	return &AdminModule{Admin: adm}
}

func (a *App) wireAdmin() {
	c := a.cfg
	a.admin = NewAdminModule(AdminDeps{Store: a.agents.Store, Deck: a.agents.Deck, Server: a.web.Server, Ctl: a.agents.Ctl,
		Self: c.Self, LogFile: c.LogFile, Version: c.Version, ConfigProblem: c.ConfigProblem, ServiceManager: c.ServiceManager})
	a.records.admin(a.admin.Admin)
}

// newAdmin makes the management API before the Deck Link manager, which asks
// it which registered ports it may open (the flasher borrows them).
func newAdmin(st *store.Store, srv *server.Server, self, logFile, version string, manager func() (service.Manager, error)) *admin.Admin {
	if logFile == "" {
		logFile = paths.Log()
	}
	upd := update.New(version)
	home, _ := os.UserHomeDir()
	a := &admin.Admin{
		Version: version, Platform: runtime.GOOS + "/" + runtime.GOARCH, Install: upd.Kind, Started: time.Now(),
		Store: st, Devices: srv.Devices, Config: paths.Config(), DataDir: paths.Data(), LogFile: logFile,
		ListPorts: serial.List, Flasher: flash.SerialFlasher{},
		// One release reader for both: the app's updates and the boards' firmware
		// share its cache and its one-download-at-a-time lock.
		Updater: upd, Firmware: &firmware.Client{Releases: upd.Releases},
		Open: proc.Open, Exe: self, MagicChanged: srv.MagicChanged,
		Tokens: srv.Tokens, MCPURL: "http://" + srv.LocalAddr + "/mcp",
		// Its queries and commands are sent as the caller the listener
		// checked, and a refusal goes to the deck's audit log, once: the
		// listener writes the line of every command.
		Caller: server.Checked, Audit: srv.Audit, Audited: server.Audited,
	}
	if home != "" {
		a.CLIDir = filepath.Join(home, ".local", "bin")
		if runtime.GOOS == "linux" {
			a.Tray = &autostart.Tray{Home: home}
		}
	}
	if manager != nil {
		if m, err := manager(); err == nil {
			a.Login = m
		}
	}
	return a
}

// wireRestart gives the management API the deck's restarts (the daemon's,
// or the demo's simulated ones) and puts each outcome in the audit log.
func wireRestart(adm *admin.Admin, ctl controller.Controller, srv *server.Server) {
	r, ok := ctl.(controller.RestartLog)
	if !ok {
		return
	}
	adm.Restarter = r
	adm.RestartOn = srv.RestartOn
	if d, ok := ctl.(*daemon.Daemon); ok {
		d.Audit = func(res model.RestartResult) {
			code := http.StatusOK
			switch res.Result {
			case model.RestartFailed:
				code = http.StatusUnprocessableEntity
			case model.RestartSkipped:
				code = http.StatusConflict
			}
			detail := res.Result
			if res.Reason != "" {
				detail += ": " + res.Reason
			}
			srv.Audit.Log(devices.AuditEntry{Device: "restart", Action: "restart " + res.ID, Status: code, Detail: detail})
		}
	}
}

// errDemoConfig: a demo deck never changes config.json (Settings in the
// demo edits its own copy).
var errDemoConfig = errors.New("a demo deck doesn't change config.json: stop it to change settings, or use its Settings page")

// projects hands the admin API what the daemon offers and gives the deck's
// state each agent's project (Deck.Projects).
func (m *AdminModule) projects(dm *deck.Model, usageEverySession func(bool) error) {
	adm := m.Admin
	adm.UsageEverySession = usageEverySession
	// Each agent's project, by its folder.
	dm.Projects = adm
}

func (a *App) wireProjects() { a.admin.projects(a.agents.Deck, a.agents.UsageEverySession) }

// RoutesDeps is what the admin API's routes need, once Deck Link and the
// device listener are wired.
type RoutesDeps struct {
	Server      *server.Server
	Handlers    *listeners.Handlers
	Hub         *decklink.Hub
	Ports       *decklink.Manager
	WifiDefault *decklink.WifiDefault
	Network     bool // the device listener is on
	Demo        bool
}

// routes hands the app Bluetooth and the update checks, and gives the admin
// API the boards, the links and the network listener (Admin.Bluetooth,
// Server.Admin). On a demo deck the CLI's config edits are refused.
func (m *AdminModule) routes(r *runner, d RoutesDeps) {
	adm, srv := m.Admin, d.Server
	var runBluetooth func(context.Context)
	adm.Bluetooth, runBluetooth = newBluetooth(srv, d.Hub, d.Demo) // bluetooth.go
	r.run("bluetooth", runBluetooth)
	wireAdmin(adm, srv, d.Hub, d.Ports, d.WifiDefault, d.Network, d.Demo)
	if !d.Demo {
		r.run("update checks", adm.RunUpdates)
	}
	// A demo deck refuses the CLI's config edits: its settings are its own
	// copy, and agentctl get reads the data folder's file, which a demo never
	// writes.
	if d.Demo {
		d.Handlers.EditConfig = func(local.ConfigEdit) (string, error) { return "", errDemoConfig }
	}
}

func (a *App) wireAdminRoutes() {
	a.admin.routes(&a.runner, RoutesDeps{Server: a.web.Server, Handlers: a.web.Handlers, Hub: a.link.Hub, Ports: a.link.Ports,
		WifiDefault: a.link.WifiDefault, Network: a.devices.TLS != nil, Demo: a.cfg.Demo})
}

// The release catalog is what the hub serves boards on Wi-Fi from.
var (
	_ decklink.FirmwareSource = boarddesk.OTASource{}
	_ decklink.BoardTyper     = boarddesk.OTASource{}
)

// wireAdmin connects the management API to Deck Link and the listeners
// (the app runs its update checks). demo: made-up boards, ports and releases.
func wireAdmin(a *admin.Admin, srv *server.Server, hub *decklink.Hub, links *decklink.Manager, wifi *decklink.WifiDefault, network, demo bool) {
	a.Links, a.PortStatus = hub.Links, links.Status
	a.WifiSSID, a.WifiDefault = wifi.SSID, srv.LinkWifiDefault
	a.SendWifi, a.SendDefault = hub.SendWifi, hub.SendDefault
	a.NetworkOn = network
	a.PairInfo = func() (string, string) {
		if srv.CA == nil {
			return "", ""
		}
		return srv.DeviceURL, srv.CA.Fingerprint()
	}

	// Over-the-air updates for boards on Wi-Fi: the hub offers them and serves
	// the images from the same release catalog the flasher uses; its progress
	// reaches the jobs through hub.OnFirmware (set where the hub is made).
	// Boards on USB update through the flasher.
	if c, ok := a.Firmware.(*firmware.Client); ok {
		hub.SetFirmwareSource(boarddesk.OTASource{Client: c})
	}
	a.OTA, a.Local = hub, hub
	if st, ok := srv.Ctl.(projectsvc.Starter); ok {
		a.Starter = st // Home starts agents in a project
		a.Prompts = srv.Commands
	}

	if demo {
		if err := admin.UseDemo(a); err != nil {
			log.Printf("settings demo: %v", err)
		}
	}
	srv.Admin = a.Handler()
	srv.AdminRead = a.ViewRead
}
