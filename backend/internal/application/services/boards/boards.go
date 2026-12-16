// Package boards is the service behind the boards and USB ports pages on
// this computer: the lists, and the actions on a board or a port. Every
// query and command works on this computer only: the bus refuses it from
// the network, and the management API that sends it is never on the
// network listener.
//
// What each one reads and does is the desk's (Desk), which reads the boards
// through Deck Link's port (ports/out/boardlink); the firmware commands of
// the same pages are the firmware service's (services/firmware), checked
// by the same desk.
package boards

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/devicechange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/buildlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/devicelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/portlist"
)

// Answer is what an action answers when it went through: the status the
// management API writes and the body (nil: none). An action that was
// turned down answers a *Refusal (apperrors) instead.
type Answer struct {
	Status int
	Body   any
}

// Desk answers each query and runs each command. A list answers its body;
// a check that fails answers a *Refusal.
type Desk interface {
	PortList(ctx context.Context, q portlist.PortListQuery) (any, error)
	PortChange(ctx context.Context, c portchange.PortChangeCommand) (Answer, error)
	DeviceList(ctx context.Context, q devicelist.DeviceListQuery) (any, error)
	DeviceChange(ctx context.Context, c devicechange.DeviceChangeCommand) (Answer, error)
	BuildList(ctx context.Context, q buildlist.BuildListQuery) (any, error)
}

// Register puts the pages' queries and commands on b, answered by desk.
func Register(b *bus.Bus, desk Desk) {
	bus.Register(b, desk.PortList)
	bus.Register(b, desk.PortChange)
	bus.Register(b, desk.DeviceList)
	bus.Register(b, desk.DeviceChange)
	bus.Register(b, desk.BuildList)
}
