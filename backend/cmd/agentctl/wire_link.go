package main

import (
	"context"
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/link"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pki"
)

// wifi picks the secret store for Wi-Fi passwords and bot tokens, and
// builds the default Wi-Fi network for boards.
// needs: demoMode
// sets: wifiStore, wifiDefault
func (w *wiring) wifi() {
	demoMode := w.demoMode

	// The default Wi-Fi network for boards plugged in over USB: its password in
	// the OS secret store (the login Keychain on macOS), never in a file here.
	var wifiStore pki.Keystore = pki.DefaultKeystore(paths.Data())
	if *demoMode { // a demo never touches the real secret store
		wifiStore = pki.FileKeystore{Dir: filepath.Join(paths.Data(), "keys")}
	}
	wifiDefault := &link.WifiDefault{Store: wifiStore}

	w.wifiStore, w.wifiDefault = wifiStore, wifiDefault
}

// link starts Deck Link: the hub for boards and the manager of serial ports.
// needs: srv, adm, wifiDefault
// sets: hub, links; srv.LinkUpgrade, srv.LinkStatus, srv.LinkWifi*, srv.LinkFirmware*
func (w *wiring) link() {
	srv, adm, wifiDefault := w.srv, w.adm, w.wifiDefault

	hub := &link.Hub{Wifi: wifiDefault, OnFirmware: adm.FirmwareChanged} // updates over Wi-Fi feed admin jobs
	links := &link.Manager{Deck: link.ServerDeck{S: srv}, Hub: hub, Wifi: wifiDefault,
		Ports: func() []link.PortConfig { return adm.LinkPorts(loadConfig().Link.Ports) }}
	go links.Run(context.Background())
	srv.LinkUpgrade = link.UpgradeHandler(link.ServerDeck{S: srv}, hub)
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

	w.hub, w.links = hub, links
}
