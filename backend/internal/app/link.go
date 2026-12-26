package app

import (
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// LinkDeps is what Deck Link needs first.
type LinkDeps struct {
	Demo     bool
	Keystore pki.Keystore // the OS secret store (Config.Keystore)
}

// LinkModule is Deck Link: the secret store for Wi-Fi passwords and bot
// tokens, the default Wi-Fi network for boards, and (once connect ran) the
// hub for boards and the manager of serial ports.
type LinkModule struct {
	WifiStore   pki.Keystore
	WifiDefault *decklink.WifiDefault
	Hub         *decklink.Hub
	Ports       *decklink.Manager
}

// NewLinkModule picks the secret store for Wi-Fi passwords and bot tokens,
// and builds the default Wi-Fi network for boards.
func NewLinkModule(d LinkDeps) *LinkModule {
	// The default Wi-Fi network for boards plugged in over USB: its password in
	// the OS secret store (the login Keychain on macOS), never in a file here.
	wifiStore := d.Keystore
	if d.Demo { // a demo never touches the real secret store
		wifiStore = pki.FileKeystore{Dir: filepath.Join(paths.Data(), "keys")}
	}
	return &LinkModule{WifiStore: wifiStore, WifiDefault: &decklink.WifiDefault{Store: wifiStore}}
}

func (a *App) wireWifi() {
	a.link = NewLinkModule(LinkDeps{Demo: a.cfg.Demo, Keystore: a.cfg.keystore()})
}

// ConnectDeps is what the hub and the port manager need.
type ConnectDeps struct {
	Server    *server.Server
	Admin     *admin.Admin
	LinkPorts func() []boardlink.PortConfig // config.json's, as it is now
}

// connect starts Deck Link: the hub for boards and the manager of serial
// ports. It sets the server's Link* fields.
func (m *LinkModule) connect(r *runner, d ConnectDeps) {
	srv, adm, wifiDefault := d.Server, d.Admin, m.WifiDefault

	hub := &decklink.Hub{Wifi: wifiDefault, OnFirmware: adm.FirmwareChanged} // updates over Wi-Fi feed admin jobs
	links := &decklink.Manager{Deck: decklink.ServerDeck{S: srv}, Hub: hub, Wifi: wifiDefault,
		Ports: func() []boardlink.PortConfig { return adm.LinkPorts(d.LinkPorts()) }}
	r.run("deck link ports", links.Run)
	srv.LinkUpgrade = decklink.UpgradeHandler(decklink.ServerDeck{S: srv}, hub)
	srv.LinkStatus = func() any {
		return map[string]any{"ports": links.Status(), "boards": hub.Links(), "wifiDefault": wifiDefault.SSID()}
	}
	srv.LinkWifi = hub.SendWifi
	srv.LinkWifiDefault = func(ssid, password string, forget bool) error {
		if forget {
			return wifiDefault.Clear()
		}
		return wifiDefault.Set(ssid, password)
	}
	srv.LinkWifiUseDefault = hub.SendDefault
	srv.LinkFirmware, srv.LinkFirmwareStatus = hub.UpdateFromFile, func() any { return hub.Firmware() }

	m.Hub, m.Ports = hub, links
}

func (a *App) wireLink() {
	a.link.connect(&a.runner, ConnectDeps{Server: a.web.Server, Admin: a.admin.Admin, LinkPorts: a.cfg.LinkPorts})
}
