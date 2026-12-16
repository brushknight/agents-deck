// Package servicerestart is the command that restarts the deck's service through what
// starts it at login (Settings, Restart the service).
// It works on this computer only: the management API is never on the
// network listener, and the bus refuses it from the network all the same.
package servicerestart

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ServiceRestartCommand restarts the service.
type ServiceRestartCommand struct {
	Caller access.Caller // set by the transport
}

func (ServiceRestartCommand) Name() string            { return "POST /admin/v1/restart" }
func (ServiceRestartCommand) Need() access.Scope      { return access.Admin }
func (ServiceRestartCommand) Surface() access.Surface { return access.Local }
func (c ServiceRestartCommand) By() access.Caller     { return c.Caller }
