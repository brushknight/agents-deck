package admin

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/diagnosticsget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	boardsvc "github.com/brushknight/agents-deck/backend/internal/application/services/boards"
	chatsvc "github.com/brushknight/agents-deck/backend/internal/application/services/chat"
	controlsvc "github.com/brushknight/agents-deck/backend/internal/application/services/control"
	device "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	settingssvc "github.com/brushknight/agents-deck/backend/internal/application/services/settings"
	updatesvc "github.com/brushknight/agents-deck/backend/internal/application/services/update"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/logfile"
	"github.com/brushknight/agents-deck/backend/internal/proc"
)

// Diagnostics is GET /admin/v1/diagnostics (services/diagnostics): the
// report behind Copy a report, and the tail of the log.
type Diagnostics = diagsvc.Diagnostics

// diagnostics asks the diagnostics query, as the caller the listener
// checked. It works on this computer only.
func (a *Admin) diagnostics(w http.ResponseWriter, r *http.Request) {
	d, err := bus.Ask[diagnosticsget.DiagnosticsGetQuery, Diagnostics](r.Context(), a.queries(),
		diagnosticsget.DiagnosticsGetQuery{Caller: a.caller(r)})
	if err != nil {
		writeQueryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// cpu: GET /admin/v1/cpu[?top=N], the service's CPU use and its helpers',
// the whole machine's, and with top its N biggest users.
func (a *Admin) cpu(w http.ResponseWriter, r *http.Request) {
	if a.CPU == nil {
		writeErr(w, http.StatusNotFound, "this service doesn't count its CPU use")
		return
	}
	var n int
	if q := r.URL.Query().Get("top"); q != "" {
		var err error
		if n, err = strconv.Atoi(q); err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "top: how many users to list, 1 or more")
			return
		}
	}
	rep := a.CPU()
	if n > 0 {
		top := proc.CPUTop{Why: "this service doesn't list who uses the CPU", Users: []proc.CPUUser{}}
		if a.CPUTop != nil {
			top = a.CPUTop(min(n, 50))
		}
		rep.Top = &top
	}
	writeJSON(w, http.StatusOK, rep)
}

// ---- the queries ------------------------------------------------------------------

// caller is who asks: the caller the listener checked (Caller). Without
// one, nobody: an empty caller holds no scope, so the bus refuses the query
// and audits the refusal. An Admin mounted without Caller answers no query.
func (a *Admin) caller(r *http.Request) access.Caller {
	if a.Caller != nil {
		return a.Caller(r)
	}
	return access.Caller{}
}

// queries is the bus the management API asks its queries and sends its
// commands on: the diagnostics, board firmware, Bluetooth's scan and add
// (ble.go), the settings and accounts, the projects (projects.go), the
// update page, the service controls and the Telegram bridges. A refusal is
// written to the audit log.
func (a *Admin) queries() *bus.Bus {
	a.busOnce.Do(func() {
		a.bus = bus.New(nil, adminAudit{a}, nil)
		diagsvc.Register(a.bus, diagsvc.NewService(deckFacts{a}, adminLog{a}, time.Now))
		fwsvc.Register(a.bus, a.firmware())
		boardsvc.Register(a.bus, a.boards())
		device.RegisterBluetooth(a.bus, device.NewService(device.Deps{Devices: a.Devices, Radio: a.radio}))
		settingssvc.Register(a.bus, a.settingsService())
		projectsvc.RegisterPage(a.bus, a.projectBook())
		updatesvc.Register(a.bus, a.updates())
		controlsvc.Register(a.bus, a.controlService())
		if a.Telegram != nil {
			chatsvc.RegisterBridges(a.bus, chatsvc.NewBridges(a.Telegram))
		}
	})
	return a.bus
}

// writeQueryErr answers a query that failed: 403 for a refusal.
func writeQueryErr(w http.ResponseWriter, err error) {
	if errors.Is(err, apperrors.ErrForbidden) || errors.Is(err, apperrors.ErrLocalOnly) {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

// adminAudit writes the audit line the bus writes for a message: every
// refusal, in the words the API uses for one, and how a command went.
//
// The bus writes a query's line only when it refuses it, and the listeners'
// audited wrapper writes no line for a GET, so each refused query gets one
// line. The wrapper writes the line of every call that changes something,
// commands included, so the bus writes none for those (Audited): each
// command gets one line too.
type adminAudit struct{ a *Admin }

func (x adminAudit) Command(ctx context.Context, by access.Caller, action string, err error) {
	if x.a.Audit == nil || x.a.Audited != nil && x.a.Audited(ctx) {
		return
	}
	e := devices.AuditEntry{Device: by.String(), Action: action, Status: http.StatusOK}
	var refused *bus.RefusedError
	var no *apperrors.Refusal
	switch {
	case errors.As(err, &refused) && !refused.LocalOnly:
		e.Status, e.Detail = http.StatusForbidden, "refused: "+string(refused.By.Scope)+", needs "+string(refused.Need)
	case errors.As(err, &refused):
		e.Status, e.Detail = http.StatusForbidden, err.Error()
	case errors.As(err, &no):
		e.Status, e.Detail = no.Status, no.Reason
	case err != nil:
		e.Status, e.Detail = http.StatusInternalServerError, err.Error()
	}
	x.a.Audit.Log(e)
}

// adminLog is the service's log, wherever LogFile says it is now.
type adminLog struct{ a *Admin }

func (l adminLog) Tail(max int) ([]byte, error) { return logfile.File(l.a.LogFile).Tail(max) }

// deckFacts is what the report says about this deck, and the names it
// leaves out.
type deckFacts struct{ a *Admin }

// Facts: the agents' tools, the boards, the ports, the updater, then the
// settings and the firmware catalog, read in that order.
func (x deckFacts) Facts() deckfacts.Facts {
	a := x.a
	f := deckfacts.Facts{Version: a.Version, Install: a.Install, Platform: a.Platform, GoVersion: runtime.Version(),
		Started: a.Started, DataDir: a.DataDir, LogFile: a.LogFile, NetworkOn: a.NetworkOn}
	if a.Store != nil {
		for _, ag := range a.state().Agents {
			t := ag.Tool
			if ag.App != "" {
				t = ag.App
			}
			f.Tools = append(f.Tools, t)
		}
	}
	for _, row := range a.deviceRows() {
		f.Boards = append(f.Boards, deckfacts.Board{State: row.State, Online: row.Online, Kind: row.Kind, Model: row.Model,
			Type: row.Type, Firmware: row.Firmware, Connection: row.Connection})
	}
	for _, p := range a.portRows() {
		f.Ports = append(f.Ports, p.State)
	}
	u := a.updates().State()
	f.Update = deckfacts.Update{State: u.State, Version: u.Version, Error: u.Error}
	f.UpdateMode = a.updates().Mode()
	f.ReleaseKey = a.releaseKey()
	if cat, _ := a.cachedCatalog(); cat != nil {
		f.Firmware = &deckfacts.Firmware{Version: cat.Version, Boards: len(cat.Boards)}
	}
	return f
}

// Names are the names to leave out: the user and the host, every agent's
// title, folder, branch and prompt, every device's name, accounts and
// Wi-Fi networks.
func (x deckFacts) Names() []string {
	a := x.a
	var out []string
	add := func(s string) { out = append(out, s) }
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	if u, err := user.Current(); err == nil {
		add(u.Username)
		add(u.Name)
		add(u.HomeDir)
	}
	add(os.Getenv("USER"))
	add(os.Getenv("USERNAME"))
	if h, err := os.Hostname(); err == nil {
		add(h)
		add(strings.TrimSuffix(h, ".local"))
	}
	if a.Store != nil {
		st := a.state()
		add(st.Server.Name)
		for _, ag := range st.Agents {
			add(ag.Title)
			add(ag.AITitle)
			add(ag.Cwd)
			add(ag.Folder)
			add(ag.Branch)
			add(ag.LastPrompt)
			if ag.Waiting != nil {
				add(ag.Waiting.Title)
				add(ag.Waiting.Detail)
				add(ag.Waiting.Context)
			}
		}
	}
	if a.Devices != nil {
		for _, d := range a.Devices.List() {
			add(d.Name)
			add(d.BoardID)
		}
	}
	for _, n := range a.Labels() {
		add(n)
	}
	if accounts.InUse() {
		for _, ac := range accounts.List() {
			add(ac.Name)
			add(ac.Dir)
		}
	}
	if a.WifiSSID != nil {
		add(a.WifiSSID())
	}
	var links []boardlink.LinkInfo
	if a.Links != nil {
		links = a.Links()
	}
	for _, l := range links {
		if l.Net != nil {
			add(l.Net.SSID)
		}
	}
	return out
}
