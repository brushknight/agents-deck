package app

import (
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// DevicesDeps is what the network listener needs.
type DevicesDeps struct {
	Server     *server.Server
	Handlers   *listeners.Handlers
	Hub        *decklink.Hub
	DeviceAddr string       // "": no network listener
	Keystore   pki.Keystore // the CA's key (Config.Keystore)
	Host       string
	LANIPs     func() []string
	Node       NodeDeps
}

// DevicesModule is the network listener's TLS config (nil: no listener).
// It sets the server's CA, Device* and ServerFingerprint, and what the node
// module sets.
type DevicesModule struct {
	TLS *tls.Config
}

// NewDevicesModule sets up the network listener for boards, phones and
// other machines, when config.json has a deviceAddr: the certificate
// authority, the server certificate and the TLS config the listener uses.
func NewDevicesModule(r *runner, d DevicesDeps) (*DevicesModule, error) {
	srv, hub, host := d.Server, d.Hub, d.Host

	m := &DevicesModule{}
	if d.DeviceAddr != "" {
		ca, err := pki.LoadOrCreateCA(paths.CACert(), d.Keystore, strings.TrimSuffix(host, ".local"))
		if err != nil {
			return m, fmt.Errorf("certificate authority: %w", err)
		}
		hosts := append([]string{host, "localhost", "127.0.0.1"}, d.LANIPs()...)
		cert, err := ca.ServerCert(paths.ServerCert(), paths.ServerKey(), hosts)
		if err != nil {
			return m, fmt.Errorf("server certificate: %w", err)
		}
		_, port, _ := net.SplitHostPort(d.DeviceAddr)
		srv.CA, srv.DeviceURL = ca, "https://"+host+":"+port
		// Where a board on Wi-Fi finds the deck: the .local name, then the addresses.
		srv.DeviceHosts = append([]string{host}, d.LANIPs()...)
		srv.DevicePort, _ = strconv.Atoi(port)
		srv.DeviceLink = decklink.DeviceUpgradeHandler(decklink.ServerDeck{S: srv}, hub)
		srv.DeviceFirmware = decklink.FirmwareHandler(decklink.ServerDeck{S: srv}, hub) // images from the release catalog (wireAdmin)
		srv.ServerFingerprint = pki.Fingerprint(cert.Certificate[0])
		tlsConfig := d.Handlers.TLSConfig(cert)
		nd := d.Node
		nd.Announce = announceAddrs(d.DeviceAddr, host, d.LANIPs)
		nd.DeviceAddr = d.DeviceAddr
		if err := newNode(r, srv, nd, ca, port); err != nil { // node.go
			return m, err
		}
		for _, old := range []string{"device-token", "tls-cert.pem", "tls-key.pem"} { // before per-device certificates
			_ = os.Remove(filepath.Join(paths.Data(), old))
		}
		m.TLS = tlsConfig
	}
	return m, nil
}

func (a *App) wireDevices() error {
	c := a.cfg
	m, err := NewDevicesModule(&a.runner, DevicesDeps{Server: a.web.Server, Handlers: a.web.Handlers, Hub: a.link.Hub,
		DeviceAddr: c.DeviceAddr, Keystore: c.keystore(), Host: c.Host, LANIPs: c.LANIPs,
		Node: NodeDeps{Demo: c.Demo, MachineName: c.MachineName, Host: c.Host, Version: c.Version,
			OnAway: a.records.onAway(c.OnAway), Feed: a.records.Feed, HLC: a.records.HLC, Keystore: c.keystore(),
			LANAnnounce: c.LANAnnounce, LANTransport: c.LANTransport}})
	a.devices = m
	return err
}
