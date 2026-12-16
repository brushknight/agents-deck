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
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/link"
)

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
