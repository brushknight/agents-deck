package main

import (
	"context"
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/server"
)

// admin builds the admin API (Settings) and wires restarts through it.
// needs: st, deckModel, srv, self, logFile, ctl
// sets: adm
func (w *wiring) admin() {
	st, srv, self, logFile, ctl := w.st, w.srv, w.self, w.logFile, w.ctl

	adm := newAdmin(st, srv, self, *logFile)
	adm.Deck = w.deckModel
	adm.ConfigProblem = w.cfg.problem()
	wireRestart(adm, ctl, srv) // restart.go
	w.adm = adm
}

// errDemoConfig: a demo deck never changes config.json (Settings in the
// demo edits its own copy).
var errDemoConfig = errors.New("a demo deck doesn't change config.json: stop it to change settings, or use its Settings page")

// adminProjects hands the admin API what the daemon offers and gives the
// deck's state each agent's project.
// needs: deckModel, adm, usageEverySession
// sets: adm.UsageEverySession, deckModel.Projects
func (w *wiring) adminProjects() {
	dm, adm, usageEverySession := w.deckModel, w.adm, w.usageEverySession

	adm.UsageEverySession = usageEverySession
	// Each agent's project, by its folder.
	dm.Projects = adm
}

// adminRoutes hands serve Bluetooth and the update checks, and gives the admin API the boards, the
// links and the network listener.
// needs: srv, adm, hub, links, wifiDefault, deviceTLS, demoMode
// sets: adm.Bluetooth, and the admin API's boards and links; srv.EditConfig on a demo deck
func (w *wiring) adminRoutes() {
	srv, adm, hub, links, wifiDefault, deviceTLS, demoMode := w.srv, w.adm, w.hub, w.links, w.wifiDefault, w.deviceTLS, w.demoMode

	var runBluetooth func(context.Context)
	adm.Bluetooth, runBluetooth = newBluetooth(srv, hub, *demoMode) // bluetooth.go
	w.run("bluetooth", runBluetooth)
	wireAdmin(adm, srv, hub, links, wifiDefault, deviceTLS != nil, *demoMode)
	if !*demoMode {
		w.run("update checks", adm.RunUpdates)
	}
	// A demo deck refuses the CLI's config edits: its settings are its own
	// copy, and agentctl get reads the data folder's file, which a demo never
	// writes.
	if *demoMode {
		srv.EditConfig = func(server.ConfigEdit) (string, error) { return "", errDemoConfig }
	}
}
