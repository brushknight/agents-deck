package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/link"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pki"
)

// devices sets up the network listener for boards, phones and other
// machines, when config.json has a deviceAddr: the certificate authority,
// the server certificate and the TLS config the listener uses.
// needs: srv, hub, cfg, host, and what node needs
// sets: deviceTLS; srv.CA, srv.Device*, srv.ServerFingerprint, and what node sets
func (w *wiring) devices() error {
	srv, hub, cfg, host := w.srv, w.hub, w.cfg, w.host

	var deviceTLS *tls.Config
	if cfg.DeviceAddr != "" {
		ca, err := pki.LoadOrCreateCA(paths.CACert(), pki.DefaultKeystore(paths.Data()), strings.TrimSuffix(host, ".local"))
		if err != nil {
			return fmt.Errorf("certificate authority: %w", err)
		}
		hosts := append([]string{host, "localhost", "127.0.0.1"}, lanIPs()...)
		cert, err := ca.ServerCert(paths.ServerCert(), paths.ServerKey(), hosts)
		if err != nil {
			return fmt.Errorf("server certificate: %w", err)
		}
		_, port, _ := net.SplitHostPort(cfg.DeviceAddr)
		srv.CA, srv.DeviceURL = ca, "https://"+host+":"+port
		// Where a board on Wi-Fi finds the deck: the .local name, then the addresses.
		srv.DeviceHosts = append([]string{host}, lanIPs()...)
		srv.DevicePort, _ = strconv.Atoi(port)
		srv.DeviceLink = link.DeviceUpgradeHandler(link.ServerDeck{S: srv}, hub)
		srv.DeviceFirmware = link.FirmwareHandler(link.ServerDeck{S: srv}, hub) // images from the release catalog (wireAdmin)
		srv.ServerFingerprint = pki.Fingerprint(cert.Certificate[0])
		deviceTLS = srv.TLSConfig(cert)
		if err := w.node(ca, port); err != nil { // wire_node.go
			return err
		}
		for _, old := range []string{"device-token", "tls-cert.pem", "tls-key.pem"} { // before per-device certificates
			_ = os.Remove(filepath.Join(paths.Data(), old))
		}
	}

	w.deviceTLS = deviceTLS
	return nil
}
