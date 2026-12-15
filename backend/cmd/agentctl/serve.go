package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/admin"
	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pets"
	"github.com/brushknight/agents-deck/backend/internal/link"
	"github.com/brushknight/agents-deck/backend/internal/links"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pki"
	"github.com/brushknight/agents-deck/backend/internal/proc"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/service"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// wiring is what serve builds, area by area. Each area lives in its own
// wire_<area>.go, so a change to one area's wiring edits one file:
//
//	wire_agents.go    the store, the demo fleet or the daemon, stuck agents
//	wire_hats.go      hats, accounts, pets
//	wire_web.go       the web session, the server and the three listeners
//	wire_queue.go     the prompt queue
//	wire_link.go      Deck Link: the Wi-Fi default, the hub and the port manager
//	wire_admin.go     the admin API, restarts, Bluetooth
//	wire_telegram.go  the Telegram bridges
//	wire_map.go       links, map positions, projects, traffic
//	wire_cpu.go       the CPU meters, the CPU guard and the slower
//	wire_devices.go   the certificate authority and the device listener
//	wire_node.go      other machines (multi-node)
//
// Each area reads what earlier areas built from here and stores what it
// builds for later ones. Its goroutines go to w.run (wire_run.go).
type wiring struct {
	running // the root context, the goroutines and the stops (wire_run.go)

	// The flags and the setup serve did before the areas.
	demoMode, still  *bool
	fixture, logFile *string
	cfg              fileConfig
	host, self       string

	st                *store.Store
	deckModel         *deck.Model // the state every screen reads; each area hands it its source
	ctl               server.Controller
	countMessages     func(*traffic.Log, func() bool) // the real deck only (not a demo)
	lc                server.LocalController
	fleet             *demo.Demo
	usageEverySession func(bool) error // nil in a demo

	webSession string
	book       *hats.Book
	petBook    *pets.Book
	srv        *server.Server

	wifiStore   pki.Keystore
	wifiDefault *link.WifiDefault
	adm         *admin.Admin
	linkBook    *links.Book
	positions   *agentmap.Positions

	stopTelegram func() // stops the Telegram bridges; does nothing when none run

	guard *cpuguard.Guard

	hub       *link.Hub
	links     *link.Manager
	deviceTLS *tls.Config
}

func serve(args []string) error { return runService(args, serveStop) }

// runService is serve until stop closes (or a signal, or a listener fails).
func runService(args []string, stop <-chan struct{}) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	demoMode := fs.Bool("demo", false, "serve a simulated fleet instead of real agents")
	still := fs.Bool("still", false, "with --demo: a fleet that doesn't change (for tests)")
	fixture := fs.String("fixture", "", "with --demo: the fleet from the dataset `FILE` instead of the built-in one")
	logFile := fs.String("log", "", "append the log to `FILE` instead of printing it")
	after := fs.Int(strings.TrimPrefix(service.AfterFlag, "--"), 0, "wait until process `PID` (the service this one replaces) has exited")
	_ = fs.Parse(args)
	if *fixture != "" && !*demoMode {
		return errors.New("--fixture goes with --demo")
	}
	if err := paths.Ensure(); err != nil {
		return err
	}
	if err := serviceLog(*logFile); err != nil {
		return err
	}
	if *after > 0 && !service.WaitGone(*after, 30*time.Second, 100*time.Millisecond, proc.Alive) {
		log.Printf("the service this one replaces (process %d) is still running after 30s", *after)
	}
	// A service that answers on the socket is already running. A second one
	// would take its socket away (ServeUnix replaces the file) and then stop
	// on the busy web port, leaving the first one unreachable.
	if c, err := net.DialTimeout("unix", paths.Socket(), time.Second); err == nil {
		c.Close()
		return errors.New("the service is already running (agentctl status)")
	}
	defer servicePID()()
	cfg := loadConfig()
	if err := brokenConfigStop(cfg); err != nil {
		return err
	}
	if p := cfg.problem(); p != "" {
		log.Print(p)
	}
	if cfg.LocalAddr == "" || !strings.HasPrefix(cfg.LocalAddr, "127.0.0.1:") {
		return errors.New("localAddr must be 127.0.0.1:<port> (the web UI is loopback-only)")
	}
	host := localHostName()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, _ = filepath.EvalSymlinks(self)

	// The areas, in the order they are wired. The order is load-bearing:
	// each area reads what earlier ones set (see "needs" and "sets" above
	// each wire function). Their goroutines start only once all are wired
	// (w.start), and stop on w.ctx; w.shutdown saves the state last.
	w := &wiring{demoMode: demoMode, still: still, fixture: fixture, logFile: logFile, cfg: cfg, host: host, self: self}
	w.begin() // wire_run.go
	// Signals are caught from here until the stop is over: a second SIGTERM
	// or SIGHUP while it runs (a closing terminal sends more than one) is
	// swallowed, not the default kill. So signal.Stop is deferred first.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sig)
	defer w.shutdown()                 // also when an area fails: what started stops, the state is saved
	if err := w.agents(); err != nil { // wire_agents.go
		return err
	}
	if err := w.loadWebSession(); err != nil { // wire_web.go
		return err
	}
	w.hatsAndPets()   // wire_hats.go
	w.server()        // wire_web.go
	w.promptQueue()   // wire_queue.go
	w.wifi()          // wire_link.go
	w.admin()         // wire_admin.go
	w.telegram()      // wire_telegram.go
	w.adminProjects() // wire_admin.go
	w.linksAndMap()   // wire_map.go
	w.stuck()         // wire_agents.go
	w.traffic()       // wire_map.go
	w.cpu()           // wire_cpu.go
	if !*demoMode {
		w.slower() // wire_cpu.go
	}
	w.link()                            // wire_link.go
	if err := w.devices(); err != nil { // wire_devices.go, wire_node.go
		return err
	}
	w.adminRoutes()                                                                      // wire_admin.go
	w.listen()                                                                           // wire_web.go
	w.run("stall watch", func(ctx context.Context) { watchStalls(ctx, paths.Socket()) }) // watchdog.go

	// Everything is wired: now the goroutines start.
	w.start()
	select {
	case err := <-w.errc:
		return err
	case s := <-sig:
		log.Printf("stopping (%s)", sigName(s))
	case <-stop:
		log.Printf("stopping (asked from Settings)")
	}
	return nil
}
