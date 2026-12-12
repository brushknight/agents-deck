package main

import "context"

// admin builds the admin API (Settings) and wires restarts through it.
// needs: st, srv, self, logFile, ctl
// sets: adm
func (w *wiring) admin() {
	st, srv, self, logFile, ctl := w.st, w.srv, w.self, w.logFile, w.ctl

	adm := newAdmin(st, srv, self, *logFile)
	adm.ConfigProblem = w.cfg.problem()
	wireRestart(adm, ctl, srv) // restart.go

	w.adm = adm
}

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
// sets: adm.Bluetooth, and the admin API's boards and links
func (w *wiring) adminRoutes() {
	srv, adm, hub, links, wifiDefault, deviceTLS, demoMode := w.srv, w.adm, w.hub, w.links, w.wifiDefault, w.deviceTLS, w.demoMode

	var runBluetooth func(context.Context)
	adm.Bluetooth, runBluetooth = newBluetooth(srv, hub, *demoMode) // bluetooth.go
	w.run("bluetooth", runBluetooth)
	wireAdmin(adm, srv, hub, links, wifiDefault, deviceTLS != nil, *demoMode)
	if !*demoMode {
		w.run("update checks", adm.RunUpdates)
	}
}
