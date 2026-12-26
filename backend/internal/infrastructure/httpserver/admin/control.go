package admin

import (
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/clilinkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/datafolderopen"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/servicerestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/login"
	controlsvc "github.com/brushknight/agents-deck/backend/internal/application/services/control"
	cliadapter "github.com/brushknight/agents-deck/backend/internal/infrastructure/clilink"
)

// The deck's own service controls are the control service's
// (services/control): restart, the agentctl command and the data folder.
// Every handler sends its command marked Local, as the caller the listener
// checked.

// controlService is the control service over this API's fields.
func (a *Admin) controlService() *controlsvc.Service {
	return controlsvc.NewService(controlsvc.Deps{Login: adminLogin{a}, CLI: adminCLI{a}, Folder: adminFolder{a},
		Demo: func() bool { return a.Demo }})
}

// restart: POST /admin/v1/restart, through what starts it at login.
func (a *Admin) restart(w http.ResponseWriter, r *http.Request) {
	m := servicerestart.ServiceRestartCommand{Caller: a.caller(r)}
	if msg, ok := send[servicerestart.ServiceRestartCommand, string](a, w, r, m); ok {
		writeJSON(w, http.StatusAccepted, map[string]string{"message": msg})
	}
}

// cli: POST /admin/v1/cli {"installed": true|false} adds or removes the link
// to this agentctl in CLIDir. It never removes a file it didn't make.
func (a *Admin) cli(w http.ResponseWriter, r *http.Request) {
	m := clilinkset.CLILinkSetCommand{Body: r.Body, Caller: a.caller(r)}
	if st, ok := send[clilinkset.CLILinkSetCommand, clilink.State](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, st)
	}
}

// openData: POST /admin/v1/open-data-folder shows the service's folder (its
// log and settings) in the file manager on this computer.
func (a *Admin) openData(w http.ResponseWriter, r *http.Request) {
	m := datafolderopen.DataFolderOpenCommand{Caller: a.caller(r)}
	if _, ok := send[datafolderopen.DataFolderOpenCommand, struct{}](a, w, r, m); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// adminLogin is start at login (login.Login) through Login, the service
// manager: turning it on or off runs a moment after the answer went out
// (later), as it restarts or stops this service.
type adminLogin struct{ a *Admin }

func (l adminLogin) Available() bool { return l.a.Login != nil }

func (l adminLogin) Registration() login.Registration {
	reg := l.a.Login.Registration()
	return login.Registration{Registered: reg.Registered, Kind: reg.Kind, Note: reg.Note}
}

func (l adminLogin) Later(on bool) {
	if on {
		l.a.later(func() error { return l.a.Login.Install(io.Discard) })
	} else {
		l.a.later(func() error { return l.a.Login.Uninstall(io.Discard) })
	}
}

// adminCLI is the agentctl command's link in CLIDir to Exe
// (infrastructure/clilink).
type adminCLI struct{ a *Admin }

func (c adminCLI) link() cliadapter.Link { return cliadapter.Link{Dir: c.a.CLIDir, Exe: c.a.Exe} }
func (c adminCLI) State() clilink.State  { return c.link().State() }
func (c adminCLI) Set(on bool) error     { return c.link().Set(on) }

// adminFolder is the data folder, shown with Open (proc.Open).
type adminFolder struct{ a *Admin }

func (f adminFolder) CanOpen() bool { return f.a.Open != nil }
func (f adminFolder) Open() error   { return f.a.Open(f.a.DataDir) }
func (f adminFolder) Log() string   { return f.a.LogFile }

// adminTray is the tray app's autostart entry (Tray; none is unavailable).
type adminTray struct{ a *Admin }

func (t adminTray) Available() bool   { return t.a.Tray.Available() }
func (t adminTray) Enabled() bool     { return t.a.Tray.Enabled() }
func (t adminTray) Set(on bool) error { return t.a.Tray.Set(on) }
