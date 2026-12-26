package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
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
	OnAway      func() string // config.json's, as it is now
}

// newNode lets other machines join this one's workspace, on the device
// listener's port (Server.Node). NewDevicesModule calls it once the
// certificate authority is up.
func newNode(r *runner, srv *server.Server, d NodeDeps, ca *pki.CA, port string) error {
	// Multi-node: other machines join this one's workspace over the
	// same listener (/node/v1). Demo decks never join one.
	if !d.Demo {
		name := d.MachineName
		if name == "" {
			name = node.MachineName(d.Host)
		}
		if err := checkMachineName(name, log.Printf); err != nil {
			return err
		}
		srv.Node = &node.Manager{Name: name, Version: d.Version, CA: ca, Devices: srv.Devices, Audit: srv.Audit,
			Path: paths.Machines(), DevicePort: port}
		srv.Node.Dir = paths.Data()
		srv.Node.OnAway = d.OnAway
		f := openFeed(srv.Node)
		srv.Node.Feed = f
		srv.Node.WireFeed()
		srv.WireNode()
		r.run("machines", func(ctx context.Context) {
			srv.RunNode(ctx)
			<-ctx.Done()
			if f != nil {
				_ = f.Close()
			}
		})
	}
	return nil
}

// openFeed opens the workspace's shared feed (feed.db in the data folder)
// on this machine's clock. A feed that can't be opened leaves the deck
// running without one, and says why: agents, screens and the agent index
// don't need it.
func openFeed(n *node.Manager) *feed.Service {
	db, err := feeddb.Open(filepath.Join(n.Dir, feeddb.File))
	if err != nil {
		log.Printf("the shared feed is off: %v", err)
		return nil
	}
	f, err := feed.New(db, n.HLC(), time.Now)
	if err != nil {
		_ = db.Close()
		log.Printf("the shared feed is off: %v", err)
		return nil
	}
	return f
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
