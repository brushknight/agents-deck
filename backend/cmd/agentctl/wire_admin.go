package main

import (
	"context"
	"errors"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/server"
)

// admin builds the admin API (Settings) and wires restarts through it.
// needs: st, srv, self, logFile, ctl
// sets: adm
func (w *wiring) admin() {
	st, srv, self, logFile, ctl := w.st, w.srv, w.self, w.logFile, w.ctl

	adm := newAdmin(st, srv, self, *logFile)
	wireRestart(adm, ctl, srv) // restart.go
	w.adm = adm
}

// errDemoAccounts: a demo deck shows your accounts but never changes them.
var errDemoAccounts = errors.New("a demo deck doesn't change your accounts")

// adminProjects hands the admin API what the daemon offers and gives the
// store each agent's project.
// needs: st, adm, usageEverySession
// sets: adm.UsageEverySession, st.Project
func (w *wiring) adminProjects() {
	st, adm, usageEverySession := w.st, w.adm, w.usageEverySession

	adm.UsageEverySession = usageEverySession
	// Each agent's project, by its folder.
	st.Project = adm.ProjectOf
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
	// A demo deck's config edits (the CLI's) go to its own config.json, as
	// Settings' do: never the data folder's.
	if *demoMode {
		demoConfig := adm.Config
		srv.EditConfig = func(e server.ConfigEdit) (string, error) {
			if !adm.Demo { // its own folder couldn't be made: never the real file
				return "", errors.New("this demo deck has no settings of its own to edit")
			}
			if strings.HasPrefix(e.Op, "account-") {
				return "", errDemoAccounts
			}
			return applyConfigEditAt(demoConfig, e)
		}
	}
}
