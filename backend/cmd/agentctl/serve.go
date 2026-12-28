package main

import (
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

	"github.com/brushknight/agents-deck/backend/internal/app"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
)

func serve(args []string) error { return runService(args, serveStop) }

// stopping is called as a stop begins (tests hold the stop there).
var stopping = func() {}

// runService is serve until stop closes (or a signal, or a listener
// fails): it reads the flags and config.json, and the app (internal/app)
// wires the deck and runs it.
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
	if c, err := net.DialTimeout("unix", paths.FindSocket(), time.Second); err == nil {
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
	if err := httpserver.LoopbackOnly(cfg.LocalAddr); err != nil {
		return err
	}
	host := localHostName()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, _ = filepath.EvalSymlinks(self)

	// Signals are caught from here until the stop is over: a second SIGTERM
	// or SIGHUP while it runs (a closing terminal sends more than one) is
	// swallowed, not the default kill. So signal.Stop is deferred first, and
	// runs after the app's stop.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sig)
	a, err := app.New(appConfig(cfg, *demoMode, *still, *fixture, logPlace(*logFile), host, self))
	if err != nil {
		return err // New stopped what it had set up
	}
	return a.Run(sig, stop)
}

// appConfig is what the app takes from serve: the flags, config.json as
// read now, and the CLI's own config.json reads and edits for later.
func appConfig(cfg fileConfig, demo, still bool, fixture, logFile, host, self string) app.Config {
	return app.Config{
		Demo: demo, Still: still, Fixture: fixture, LogFile: logFile,
		Version: version, Host: host, Self: self,
		Daemon: cfg.Config, LocalAddr: cfg.LocalAddr, DeviceAddr: cfg.DeviceAddr, CPUGuard: cfg.CPUGuard,
		MachineName: cfg.MachineName, LANAnnounce: cfg.LANAnnounce, ConfigProblem: cfg.problem(),
		LinkPorts:  func() []boardlink.PortConfig { return loadConfig().Link.Ports },
		OnAway:     func() string { return loadConfig().OnAway },
		EditConfig: applyConfigEdit,
		LANIPs:     lanIPs,
		ServiceManager: func() (service.Manager, error) {
			m, _, err := serviceManager()
			return m, err
		},
		Stopping: func() { stopping() },
	}
}
