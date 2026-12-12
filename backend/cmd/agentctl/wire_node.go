package main

import (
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
// needs: demoMode, srv, cfg, host, machineCtx
// sets: srv.Node
func (w *wiring) node(ca *pki.CA, port string) error {
	demoMode, srv, cfg, host, machineCtx := w.demoMode, w.srv, w.cfg, w.host, w.machineCtx

	// Multi-node: other machines join this one's workspace over the
	// same listener (/node/v1). Demo decks never join one.
	if !*demoMode {
		name := cfg.MachineName
		if name == "" {
			name = node.MachineName(host)
		}
		// A machine already called local, web or telegram keeps starting:
		// it is told to rename itself instead.
		if err := devices.ValidName(name); errors.Is(err, devices.ErrReservedName) {
			log.Printf("this machine: %s (machineName in config.json)", devices.ReservedWarning(name))
		} else if err != nil {
			return fmt.Errorf("config.json machineName %q: %w", name, err)
		}
		srv.Node = &node.Manager{Name: name, Version: version, CA: ca, Devices: srv.Devices, Audit: srv.Audit,
			Path: paths.Machines(), DevicePort: port}
		srv.Node.Dir = paths.Data()
		srv.Node.OnAway = func() string { return loadConfig().OnAway }
		srv.RunNode(machineCtx)
	}
	return nil
}
