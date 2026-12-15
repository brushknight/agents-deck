package admin

import (
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/link"
)

// System is GET /admin/v1/system: what the tray app's status line shows.
// Keep the shape: the tray app reads exactly these keys.
type System struct {
	Version  string    `json:"version"`
	Platform string    `json:"platform"`
	Install  string    `json:"install"`
	Started  time.Time `json:"started"`
	Boards   struct {
		Online  int `json:"online"`
		Total   int `json:"total"`
		Pending int `json:"pending"`
	} `json:"boards"`
	Ports struct {
		New int `json:"new"`
	} `json:"ports"`
	Update struct {
		State   string `json:"state"`
		Version string `json:"version"`
	} `json:"update"`
	FirmwareUpdates int `json:"firmware_updates"`
	// CPU is the CPU guard: how busy the computer is and what is held.
	// Absent while the guard is off.
	CPU *cpuguard.State `json:"cpu,omitempty"`
	// ConfigProblem: config.json was broken when the service started, and
	// it runs closed until the file is fixed and it restarts.
	ConfigProblem string `json:"configProblem,omitempty"`
}

// SystemNow is the status line's numbers.
func (a *Admin) SystemNow() System {
	var s System
	s.Version, s.Platform, s.Install, s.Started = a.Version, a.Platform, a.Install, a.Started.UTC().Truncate(time.Second)
	s.ConfigProblem = a.ConfigProblem
	devs := a.deviceRows()
	for _, d := range devs {
		if d.State == "revoked" {
			continue
		}
		s.Boards.Total++
		if d.State == "waiting" {
			s.Boards.Pending++
		}
		if d.Online {
			s.Boards.Online++
		}
		if d.Update != nil && d.Status != nil && (d.Status.State == FwUpdate || d.Status.State == FwLocal) { // not when this build can't install it
			s.FirmwareUpdates++
		}
	}
	for _, p := range a.portRows() {
		if p.State == PortNew {
			s.Ports.New++
		}
	}
	u := a.updaterState()
	s.Update.State, s.Update.Version = u.State, u.Version
	if a.Guard != nil {
		if g, ok := a.Guard.State(); ok {
			s.CPU = &g
		}
	}
	return s
}

func (a *Admin) system(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.SystemNow())
}

// cpuRelease: POST /admin/v1/cpu/release is Send them now: the CPU guard
// stops holding queued prompts until the computer is calm again.
func (a *Admin) cpuRelease(w http.ResponseWriter, r *http.Request) {
	if a.Guard == nil {
		writeErr(w, http.StatusNotFound, "this service has no CPU guard")
		return
	}
	a.Guard.Release()
	g, _ := a.Guard.State()
	writeJSON(w, http.StatusOK, g)
}

// cpuSlow: POST /admin/v1/cpu/slow/{id} is Slow it (background mode for
// the agent while the computer is busy), .../full-speed/{id} is Full speed
// (out of it until the next busy spell). Both answer the guard, as release.
func (a *Admin) cpuSlow(slow bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Slower == nil || a.Guard == nil {
			writeErr(w, http.StatusNotFound, "this service doesn't slow agents")
			return
		}
		do := a.Slower.FullSpeed
		if slow {
			do = a.Slower.SlowNow
		}
		writeSlow(w, a.Guard, do(r.PathValue("id")))
	}
}

func writeSlow(w http.ResponseWriter, guard *cpuguard.Guard, err error) {
	switch {
	case errors.Is(err, cpuguard.ErrCantSlow):
		writeErr(w, http.StatusNotImplemented, err.Error())
	case errors.Is(err, cpuguard.ErrNotBusy), errors.Is(err, cpuguard.ErrNoTerminal), errors.Is(err, cpuguard.ErrNotSlowed):
		writeErr(w, http.StatusConflict, err.Error())
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	default:
		g, _ := guard.State()
		writeJSON(w, http.StatusOK, g)
	}
}

// DropCPUOverride takes an override that is over out of config.json
// (cpuguard.Guard.Ended), unless another one replaced it since.
func (a *Admin) DropCPUOverride(o cpuguard.Override) {
	err := a.editConfig(func(cfg map[string]any) error {
		g := cpuguard.FromConfig(cfg["cpuGuard"])
		if g.Override != nil && g.Override.Until.Equal(o.Until) && g.Override.Limit == o.Limit {
			g.Override = nil
			cfg["cpuGuard"] = g
		}
		return nil
	})
	if err != nil {
		log.Printf("cpu guard: can't drop the limit that is over from config.json: %v", err)
	}
}

func (a *Admin) updaterState() installer.State {
	if a.Updater == nil {
		return installer.State{State: updaterule.StateDisabled, Current: a.Version, Install: a.Install,
			Message: "This service can't update itself."}
	}
	return a.Updater.State()
}

// ---- settings -------------------------------------------------------------------

// The settings are the settings service's (services/settings, settings.go
// here): the routes send its query and commands.

// later runs fn a moment after the answer went out: it may restart or stop
// this service.
func (a *Admin) later(fn func() error) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		if err := fn(); err != nil {
			log.Printf("settings: %v", err)
		}
	}()
}

// sendDefaultToUSB gives the default network to every board on USB or Bluetooth that
// follows it (not one given its own network). It returns the board names.
func (a *Admin) sendDefaultToUSB() []string {
	sent := []string{}
	if a.SendDefault == nil || a.Links == nil {
		return sent
	}
	for _, l := range a.Links() {
		if (l.Transport != link.OverSerial && l.Transport != link.OverBLE) || !l.Approved { // in hand: never over Wi-Fi
			continue
		}
		if d, ok := a.Devices.Get(l.Board); ok && d.WifiOwn {
			continue
		}
		if code, _ := a.SendDefault(l.Board); code < 300 {
			sent = append(sent, l.Board)
		}
	}
	return sent
}

// restart: POST /admin/v1/restart, through what starts it at login.
func (a *Admin) restart(w http.ResponseWriter, r *http.Request) {
	if a.Demo {
		writeErr(w, http.StatusConflict, "demo mode: the service isn't restarted")
		return
	}
	if a.Login == nil {
		writeErr(w, http.StatusNotImplemented, "this platform has no service manager: stop agentctl serve and start it again")
		return
	}
	reg := a.Login.Registration()
	if !reg.Registered || reg.Note != "" {
		writeErr(w, http.StatusConflict, "the service isn't set to start at login, so it can't restart itself: turn on Start when I log in, or stop agentctl serve and start it again")
		return
	}
	log.Printf("restart asked from Settings")
	a.later(func() error { return a.Login.Install(io.Discard) })
	writeJSON(w, http.StatusAccepted, map[string]string{"message": "The service restarts now. Agents keep running; boards reconnect in a few seconds."})
}

// ---- the agentctl command for terminals ------------------------------------------

func (a *Admin) cliLink() string {
	if a.CLIDir == "" {
		return ""
	}
	name := "agentctl"
	if runtime.GOOS == "windows" {
		return ""
	}
	return filepath.Join(a.CLIDir, name)
}

func (a *Admin) cliState() CLIState {
	st := CLIState{}
	link := a.cliLink()
	if p, err := exec.LookPath("agentctl"); err == nil {
		st.Installed, st.Path = true, p
	}
	if link != "" && a.Exe != "" {
		if t, err := os.Readlink(link); err == nil {
			st.Installed, st.Path = true, link
			st.CanChange = t == a.Exe
		} else if _, err := os.Lstat(link); errors.Is(err, os.ErrNotExist) {
			st.CanChange = true
		}
	}
	return st
}

// cli: POST /admin/v1/cli {"installed": true|false} adds or removes the link
// to this agentctl in CLIDir. It never removes a file it didn't make.
func (a *Admin) cli(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Installed *bool `json:"installed"`
	}
	if err := readBody(r, 1024, &b); err != nil || b.Installed == nil {
		writeErr(w, http.StatusBadRequest, `body must be {"installed": true|false}`)
		return
	}
	link := a.cliLink()
	if link == "" || a.Exe == "" {
		writeErr(w, http.StatusNotImplemented, "the installer put agentctl in place; it can't be changed from here")
		return
	}
	if *b.Installed {
		if t, err := os.Readlink(link); err == nil && t == a.Exe {
			writeJSON(w, http.StatusOK, a.cliState())
			return
		}
		if _, err := os.Lstat(link); err == nil {
			writeErr(w, http.StatusConflict, link+" is already there and isn't this agentctl: remove it first")
			return
		}
		if err := os.MkdirAll(a.CLIDir, 0o755); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := os.Symlink(a.Exe, link); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		t, err := os.Readlink(link)
		if err != nil {
			writeJSON(w, http.StatusOK, a.cliState())
			return
		}
		if t != a.Exe {
			writeErr(w, http.StatusConflict, link+" points to another agentctl: it stays")
			return
		}
		if err := os.Remove(link); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, a.cliState())
}

// openData: POST /admin/v1/open-data-folder shows the service's folder (its
// log and settings) in the file manager on this computer.
func (a *Admin) openData(w http.ResponseWriter, r *http.Request) {
	if a.Open == nil {
		writeErr(w, http.StatusNotImplemented, "can't open folders here: the log is "+a.LogFile)
		return
	}
	if err := a.Open(a.DataDir); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pair: POST /admin/v1/pair {"name", "scope"}: a one-time code a phone or
// panel trades for its own certificate on the network listener.
func (a *Admin) pair(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := readBody(r, 4096, &b); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.Scope == "" {
		b.Scope = string(devices.View)
	}
	sc, err := devices.ParseScope(b.Scope)
	if err == nil {
		err = devices.ValidName(b.Name)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	url, ca := "", ""
	if a.PairInfo != nil {
		url, ca = a.PairInfo()
	}
	if url == "" || a.Devices == nil {
		writeErr(w, http.StatusConflict, "devices can't connect over the network: turn on Let paired devices connect over the network, then restart the service")
		return
	}
	code, expires, err := a.devices().Code(b.Name, sc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": b.Name, "scope": string(sc), "code": code, "url": url, "ca": ca,
		"expires": expires.UTC().Format(time.RFC3339)})
}
