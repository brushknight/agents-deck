// Package app is the composition root: the only place that knows every
// package. New builds the deck module by module, in a fixed order, and Run
// runs it until a signal, a stop or a failed listener; then it stops what
// it started and saves the state last. `agentctl serve` parses its flags
// and config.json into a Config and calls New and Run.
//
// One file per module, each with its XxxDeps (what it needs from earlier
// ones), its XxxModule (what it builds for later ones) and NewXxxModule:
//
//	agents.go    the store, the demo fleet or the daemon, stuck agents
//	hats.go      hats, accounts, pets
//	web.go       the web session, the server and the three listeners
//	queue.go     the prompt queue
//	link.go      Deck Link: the Wi-Fi default, the hub and the port manager
//	admin.go     the admin API, restarts, Bluetooth
//	telegram.go  the Telegram bridges
//	records.go   the shared feed: projects, links, the map, workspace settings
//	maps.go      links, map positions, projects, traffic
//	cpu.go       the CPU meters, the CPU guard and the slower
//	devices.go   the certificate authority and the device listener
//	node.go      other machines (multi-node)
//
// The modules hand their goroutines to the runner (run.go), which starts
// them once every module is wired.
package app

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"syscall"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mdns"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
)

// Config is what `agentctl serve` hands the app: its flags, config.json as
// it read it at the start, and what only the CLI knows.
type Config struct {
	Demo    bool   // --demo: a simulated fleet instead of real agents
	Still   bool   // --still: with Demo, a fleet that doesn't change (tests)
	Fixture string // --fixture: with Demo, the fleet from this dataset file
	LogFile string // --log: the log's file ("": the data folder's)

	Version string // agentctl's version
	Host    string // this computer's name (its .local name on a Mac)
	Self    string // agentctl's own path, links resolved

	// From config.json at the start.
	Daemon        daemon.Config
	LocalAddr     string          // the dashboard, on 127.0.0.1
	DeviceAddr    string          // the network listener ("": none)
	CPUGuard      json.RawMessage // cpuguard.Setting
	MachineName   string          // this machine's name in a workspace ("": from Host)
	LANAnnounce   *bool           // "lanAnnounce": announce this deck on the LAN (nil: on; lan.go)
	ConfigProblem string          // what's wrong with config.json ("": nothing)

	// config.json as it is now, read again while the deck runs: the serial
	// ports with Deck Link boards, and what to do when a machine is away.
	LinkPorts func() []boardlink.PortConfig
	OnAway    func() string
	// EditConfig makes one edit of config.json the CLI sends while the
	// service runs (POST /local/config).
	EditConfig func(local.ConfigEdit) (string, error)
	// Keystore is the OS secret store (nil: the default,
	// pki.DefaultKeystore of the data folder). A real deck keeps the Wi-Fi
	// password and the bot tokens in it; a demo keeps those in a file
	// keystore under the data folder instead. Any deck with a device
	// address, a demo too, keeps the certificate authority's key in it.
	Keystore pki.Keystore
	// LANIPs are this computer's non-loopback IPv4 addresses.
	LANIPs func() []string
	// LANTransport opens LAN discovery's sockets (nil: UDP multicast on
	// port 5353; lan.go).
	LANTransport func() (mdns.Transport, error)
	// ServiceManager starts the service at login (the admin page's switch).
	ServiceManager func() (service.Manager, error)
	// Stopping is called as a stop begins (nil: nothing; tests hold the
	// stop there).
	Stopping func()
}

// keystore is Config.Keystore, or the default one.
func (c Config) keystore() pki.Keystore {
	if c.Keystore != nil {
		return c.Keystore
	}
	if dir := paths.TestDeckKeys(); dir != "" {
		// A deck a test made, in a data folder of its own (the
		// end-to-end tests, backend/test/e2e): its keys stay in that
		// folder. The guard keeps tests off the login Keychain, and a
		// device listener needs the CA's key.
		return pki.FileKeystore{Dir: dir}
	}
	return pki.DefaultKeystore(paths.Data())
}

// App is the deck, wired. Run runs it.
type App struct {
	runner
	cfg Config

	agents   *AgentsModule
	hats     *HatsModule
	web      *WebModule
	records  *RecordsModule
	queue    *QueueModule
	link     *LinkModule
	admin    *AdminModule
	telegram *TelegramModule
	maps     *MapModule
	cpu      *CPUModule
	devices  *DevicesModule
}

// New wires the deck: every module, in order. Nothing runs yet. When a
// module fails, what the earlier ones set up is stopped and the state
// saved, as on a stop.
func New(cfg Config) (*App, error) {
	a := &App{cfg: cfg}
	if dir := paths.TestDeckKeys(); dir != "" && cfg.Keystore == nil {
		log.Printf("keys: files in %s (test deck)", dir)
	}
	a.begin()
	wired := false
	defer func() { // a wiring error or panic stops what was built so far
		if !wired {
			a.shutdown()
		}
	}()
	if err := a.wire(); err != nil {
		return nil, err
	}
	wired = true
	return a, nil
}

// wire builds the modules. The order is load-bearing: each module reads
// what earlier ones built (its Deps) and builds what later ones read (its
// Module).
func (a *App) wire() error {
	if err := a.wireAgents(); err != nil {
		return err
	}
	session, err := loadWebSession()
	if err != nil {
		return err
	}
	a.wireHats()
	a.wireWeb(session)
	a.wireFeed()
	a.wireQueue()
	a.wireWifi()
	a.wireAdmin()
	a.wireTelegram()
	a.wireProjects()
	a.wireMap()
	a.wireStuck()
	a.wireTraffic()
	a.wireCPU()
	if !a.cfg.Demo {
		a.wireSlower()
	}
	a.wireLink()
	if err := a.wireDevices(); err != nil {
		return err
	}
	a.wireRecords()
	a.wireAdminRoutes()
	a.wireListeners()
	a.run("stall watch", func(ctx context.Context) { watchStalls(ctx, paths.Socket()) }) // watchdog.go
	return nil
}

// Run starts everything New wired and runs it until a listener fails, a
// signal comes on sig or stop closes. Then it stops what it started and
// saves the state: on return nothing it started is left running.
func (a *App) Run(sig <-chan os.Signal, stop <-chan struct{}) error {
	defer a.shutdown()
	a.start()
	select {
	case err := <-a.errc:
		return err
	case s := <-sig:
		log.Printf("stopping (%s)", sigName(s))
	case <-stop:
		log.Printf("stopping (asked from Settings)")
	}
	return nil
}

// shutdown stops the app, once (runner.shutdown): the Telegram bridges
// finish what they deliver, then the state is saved, the pets last.
func (a *App) shutdown() {
	var stopTelegram func()
	if a.telegram != nil {
		stopTelegram = a.telegram.Stop
	}
	a.runner.shutdown(a.cfg.Stopping, stopTelegram, func() {
		if a.agents != nil && a.agents.Store != nil {
			a.agents.Store.Flush()
		}
		if a.hats != nil && a.hats.Pets != nil {
			_ = a.hats.Pets.Save()
		}
		a.records.close()
	})
}

// sigName says which signal stopped the service, for the log: SIGTERM is
// launchd or systemd (agentctl install, a restart, logging out), SIGINT is
// Ctrl-C.
func sigName(s os.Signal) string {
	switch s {
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGHUP:
		return "SIGHUP"
	}
	return s.String()
}
