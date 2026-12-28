package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mdns"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/viewstore"
)

// NodeDeps is what other machines need, besides the server, the
// certificate authority and the device listener's port.
type NodeDeps struct {
	Demo        bool
	MachineName string // config.json's ("": from Host)
	Host        string
	Version     string
	OnAway      func() string // the workspace's, as it is now
	// Announce is where other machines can reach this one's device listener
	// (announceAddrs); NewDevicesModule sets it, and DeviceAddr.
	Announce   func() []string
	DeviceAddr string
	// LANAnnounce is config.json's "lanAnnounce" (nil: not set, on);
	// LANTransport opens LAN discovery's sockets (nil: UDP multicast; tests
	// pass memory). See lan.go.
	LANAnnounce  *bool
	LANTransport func() (mdns.Transport, error)
	// Feed is the shared feed the records module opened, on HLC, this
	// machine's clock (nil: none, as in a demo).
	Feed *feed.Service
	HLC  *clock.HLC
	// Keystore keeps the feed key (pki.LoadFeedSealer), next to the CA's.
	Keystore pki.Keystore
}

// newNode lets other machines join this one's workspace, on the device
// listener's port (Server.Node). NewDevicesModule calls it once the
// certificate authority is up.
func newNode(r *runner, srv *server.Server, d NodeDeps, ca *pki.CA, port string) error {
	// Multi-node: other machines join this one's workspace over the
	// same listener (/node/v1). Demo decks never join one.
	if !d.Demo {
		name := machineName(d.MachineName, d.Host)
		if err := checkMachineName(name, log.Printf); err != nil {
			return err
		}
		srv.Node = &node.Manager{Name: name, Version: d.Version, CA: ca, Devices: srv.Devices, Audit: srv.Audit,
			Path: paths.Machines(), DevicePort: port}
		srv.Node.Dir = paths.Data()
		srv.Node.OnAway = d.OnAway
		srv.Node.Announce = d.Announce
		srv.Node.Panes = tmux.Panes{} // agentctl attach from another machine
		// Viewing this machine from another one: off until its owner sets a
		// view password here (agentctl machines view-password).
		srv.Node.Views = viewsvc.NewService(viewstore.Files{Password: paths.ViewPassword(), Tries: paths.ViewAttempts()}, srv.Audit, time.Now)
		if d.HLC != nil {
			srv.Node.SetHLC(d.HLC) // the feed's: one clock per machine
		}
		if d.Feed != nil {
			srv.Node.Feed = d.Feed
			// This machine seals what it writes to the feed with its feed
			// key, bound to its name by its CA. Without one (the key store
			// can't be read), its writes stay unsealed and the others
			// leave them out; it still checks theirs.
			if d.Keystore != nil {
				if s, err := pki.LoadFeedSealer(d.Keystore, ca, name); err != nil {
					log.Printf("the shared feed: no feed key: %v", err)
				} else {
					srv.Node.FeedSealer = s
				}
			}
		}
		srv.Node.WireFeed()
		srv.WireNode()
		startLAN(r, srv.Node, d, port) // lan.go
		r.run("machines", func(ctx context.Context) { <-srv.RunNode(ctx) })
	}
	return nil
}

// announceAddrs is where other machines can reach the device listener on
// deviceAddr, for the hello (node/addresses.go). A listener on one address
// is reached there only. One on every address (":7341", "0.0.0.0:7341") is
// reached on each LAN address, read again for every hello (Wi-Fi changes,
// a VPN comes up), and on the computer's .local name.
func announceAddrs(deviceAddr, host string, lanIPs func() []string) func() []string {
	h, port, err := net.SplitHostPort(deviceAddr)
	if err != nil {
		return nil
	}
	if ip := net.ParseIP(h); h != "" && (ip == nil || !ip.IsUnspecified()) {
		return func() []string { return []string{deviceAddr} }
	}
	return func() []string {
		var out []string
		var ips []string
		if lanIPs != nil {
			ips = lanIPs()
		}
		for _, ip := range ips {
			out = append(out, net.JoinHostPort(ip, port))
		}
		if strings.HasSuffix(host, ".local") {
			out = append(out, net.JoinHostPort(host, port))
		}
		return out
	}
}

// machineName is this machine's name in a workspace: config.json's, else
// one made from the host name.
func machineName(configured, host string) string {
	if configured != "" {
		return configured
	}
	return node.MachineName(host)
}

// checkMachineName: this machine's name must be a valid device name. One
// already called local, web or telegram keeps starting, with a line in the
// log to rename it: it can't invite or join until it is.
func checkMachineName(name string, logf func(string, ...any)) error {
	err := devices.ValidName(name)
	switch {
	case errors.Is(err, devices.ErrReservedName):
		logf("this machine: %s (machineName in config.json)", devices.ReservedWarning(name))
		return nil
	case err != nil:
		return fmt.Errorf("config.json machineName %q: %w", name, err)
	}
	return nil
}
