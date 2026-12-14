package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/node"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/pki"
)

// node lets other machines join this one's workspace, on the device
// listener's port. devices calls it once the certificate authority is up.
// needs: demoMode, srv, cfg, host
// sets: srv.Node
func (w *wiring) node(ca *pki.CA, port string) error {
	demoMode, srv, cfg, host := w.demoMode, w.srv, w.cfg, w.host

	// Multi-node: other machines join this one's workspace over the
	// same listener (/node/v1). Demo decks never join one.
	if !*demoMode {
		name := cfg.MachineName
		if name == "" {
			name = node.MachineName(host)
		}
		if err := checkMachineName(name, log.Printf); err != nil {
			return err
		}
		srv.Node = &node.Manager{Name: name, Version: version, CA: ca, Devices: srv.Devices, Audit: srv.Audit,
			Path: paths.Machines(), DevicePort: port}
		srv.Node.Dir = paths.Data()
		srv.Node.OnAway = func() string { return loadConfig().OnAway }
		srv.WireNode()
		w.run("machines", func(ctx context.Context) { srv.RunNode(ctx); <-ctx.Done() })
	}
	return nil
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
