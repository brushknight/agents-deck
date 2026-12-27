package app

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// NodeDeps is what other machines need, besides the server, the
// certificate authority and the device listener's port.
type NodeDeps struct {
	Demo        bool
	MachineName string // config.json's ("": from Host)
	Host        string
	Version     string
	OnAway      func() string // the workspace's, as it is now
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
		r.run("machines", func(ctx context.Context) { srv.RunNode(ctx); <-ctx.Done() })
	}
	return nil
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
