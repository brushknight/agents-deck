package admin

import (
	"io"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/accounts"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/accountcolor"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/accountdefault"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/settingspatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/settingsget"
	settingssvc "github.com/brushknight/agents-deck/backend/internal/application/services/settings"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// The settings and the Claude accounts are the settings service's
// (services/settings). Every handler here asks its query or sends its
// command marked Local, as the caller the listener checked; what a setting
// reaches beyond config.json is settingsHost.

// Settings is GET /admin/v1/settings: every setting as one document.
type Settings = settingssvc.Settings

// SettingsPatch is PATCH /admin/v1/settings: only the keys given change.
type SettingsPatch = settingssvc.Patch

// CLIState: whether the agentctl command is there for terminals.
type CLIState = settingssvc.CLIState

// Notification and update modes (settingssvc).
const (
	NotifyOff       = settingssvc.NotifyOff
	NotifyAttention = settingssvc.NotifyAttention
	NotifyFinished  = settingssvc.NotifyFinished

	UpdatesNotify = settingssvc.UpdatesNotify
	UpdatesAuto   = settingssvc.UpdatesAuto
	UpdatesOff    = settingssvc.UpdatesOff

	RestoreAsk  = settingssvc.RestoreAsk
	RestoreAuto = settingssvc.RestoreAuto

	SessionsPick = settingssvc.SessionsPick
	SessionsAuto = settingssvc.SessionsAuto
)

// settingsService is the settings service over this API's config.json.
func (a *Admin) settingsService() *settingssvc.Service {
	return settingssvc.NewService(adminConfig{a}, settingsHost{a}, adminAccounts{}, time.Now)
}

// SettingsNow is every setting as it is now.
func (a *Admin) SettingsNow() Settings { return a.settingsService().Now() }

// getSettings: GET /admin/v1/settings.
func (a *Admin) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := bus.Ask[settingsget.SettingsGetQuery, Settings](r.Context(), a.queries(),
		settingsget.SettingsGetQuery{Caller: a.caller(r)})
	if err != nil {
		writeQueryErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// patchSettings: PATCH /admin/v1/settings.
func (a *Admin) patchSettings(w http.ResponseWriter, r *http.Request) {
	m := settingspatch.SettingsPatchCommand{Body: r.Body, Caller: a.caller(r)}
	if res, ok := send[settingspatch.SettingsPatchCommand, map[string]any](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, res)
	}
}

// accountDefault: POST /admin/v1/accounts/{name}/default: new agents start
// in that account (agentctl accounts default <name>).
func (a *Admin) accountDefault(w http.ResponseWriter, r *http.Request) {
	m := accountdefault.AccountDefaultCommand{Account: r.PathValue("name"), Caller: a.caller(r)}
	if _, ok := send[accountdefault.AccountDefaultCommand, struct{}](a, w, r, m); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// accountColor: POST /admin/v1/accounts/{name}/color {"color"}.
func (a *Admin) accountColor(w http.ResponseWriter, r *http.Request) {
	m := accountcolor.AccountColorCommand{Account: r.PathValue("name"), Body: r.Body, Caller: a.caller(r)}
	if _, ok := send[accountcolor.AccountColorCommand, struct{}](a, w, r, m); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// adminConfig is this API's config.json (Config) through its one owner
// (configfile): every edit is refused while the deck runs closed on a
// broken file (editConfig).
type adminConfig struct{ a *Admin }

func (c adminConfig) Read() map[string]any                         { return c.a.readConfig() }
func (c adminConfig) Broken() error                                { return configfile.At(c.a.Config).Broken() }
func (c adminConfig) Edit(fn func(cfg map[string]any) error) error { return c.a.editConfig(fn) }

// adminAccounts are the Claude accounts in the data folder's config.json
// (accounts.Edit).
type adminAccounts struct{}

func (adminAccounts) SetDefault(name string) error {
	return editAccount(func(list []accounts.Account, _ string) ([]accounts.Account, string, bool) {
		for _, ac := range list {
			if ac.Name == name {
				return list, name, true
			}
		}
		return nil, "", false
	})
}

func (adminAccounts) SetColor(name, color string) error {
	return editAccount(func(list []accounts.Account, def string) ([]accounts.Account, string, bool) {
		found := false
		for i := range list {
			if list[i].Name == name {
				list[i].Color, found = color, true
			}
		}
		return list, def, found
	})
}

// editAccount changes the account list and default with fn; fn says
// whether it found the account, and when it didn't nothing is written and
// the answer is ErrNoAccount.
func editAccount(fn func(list []accounts.Account, def string) ([]accounts.Account, string, bool)) error {
	return accounts.Edit(func(list []accounts.Account, def string) ([]accounts.Account, string, error) {
		list, def, found := fn(list, def)
		if !found {
			return nil, "", settingssvc.ErrNoAccount
		}
		return list, def, nil
	})
}

// settingsHost is what a setting reaches beyond config.json
// (settingssvc.Host): this computer and the running service.
type settingsHost struct{ a *Admin }

var _ settingssvc.Host = settingsHost{}

func (h settingsHost) HasLogin() bool { return h.a.Login != nil }

func (h settingsHost) Login() settingssvc.Login {
	reg := h.a.Login.Registration()
	return settingssvc.Login{Registered: reg.Registered, Kind: reg.Kind, Note: reg.Note}
}

func (h settingsHost) LoginLater(on bool) {
	if on {
		h.a.later(func() error { return h.a.Login.Install(io.Discard) })
	} else {
		h.a.later(func() error { return h.a.Login.Uninstall(io.Discard) })
	}
}

func (h settingsHost) TrayAvailable() bool       { return h.a.Tray.Available() }
func (h settingsHost) TrayEnabled() bool         { return h.a.Tray.Enabled() }
func (h settingsHost) SetTray(on bool) error     { return h.a.Tray.Set(on) }
func (h settingsHost) CanReportUsage() bool      { return h.a.UsageEverySession != nil }
func (h settingsHost) ReportUsage(on bool) error { return h.a.UsageEverySession(on) }
func (h settingsHost) HasRegistry() bool         { return h.a.Devices != nil }
func (h settingsHost) Magic() devices.Magic      { return h.a.Devices.Settings().Magic }

func (h settingsHost) SetMagic(m devices.Magic) error {
	if err := h.a.Devices.SetMagic(m); err != nil {
		return err
	}
	if h.a.MagicChanged != nil {
		h.a.MagicChanged() // the screens learn their new part (or that it is off)
	}
	return nil
}

func (h settingsHost) WifiSSID() string {
	if h.a.WifiSSID == nil {
		return ""
	}
	return h.a.WifiSSID()
}

func (h settingsHost) CanSetWifi() bool { return h.a.WifiDefault != nil }
func (h settingsHost) SetWifi(ssid, password string, forget bool) error {
	return h.a.WifiDefault(ssid, password, forget)
}
func (h settingsHost) SendWifiToUSB() []string       { return h.a.sendDefaultToUSB() }
func (h settingsHost) StuckAfterChanged(minutes int) { h.a.settings().stuck.set(minutes) }
func (h settingsHost) CountMessagesChanged(on bool)  { h.a.settings().messages.set(on) }
func (h settingsHost) NetworkRunning() bool          { return h.a.NetworkOn }
func (h settingsHost) ConfigProblem() string         { return h.a.ConfigProblem }
func (h settingsHost) CLI() CLIState                 { return h.a.cliState() }
func (h settingsHost) Demo() bool                    { return h.a.Demo }

func (h settingsHost) Touch() {
	if h.a.Store != nil {
		h.a.Store.Touch()
	}
}

func (h settingsHost) GuardChanged(g cpuguard.Setting) {
	if h.a.Guard != nil {
		h.a.Guard.Set(g)
	}
}
