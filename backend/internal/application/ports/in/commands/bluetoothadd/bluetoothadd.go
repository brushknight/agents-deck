// Package bluetoothadd is the command that adds a board seen over
// Bluetooth: the computer pairs with it while the person types the code
// shown on the board's own screen.
package bluetoothadd

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// BluetoothAddCommand adds the board with this computer's identifier ID,
// with Scope ("view" or "act"; "" for the scope new boards get). It works
// on this computer only: a board is never added from the network.
type BluetoothAddCommand struct {
	ID     string
	Scope  string
	Caller access.Caller // set by the transport
}

func (BluetoothAddCommand) Name() string            { return "POST /admin/v1/bluetooth/boards/{id}/add" }
func (BluetoothAddCommand) Need() access.Scope      { return access.Admin }
func (BluetoothAddCommand) Surface() access.Surface { return access.Local }
func (c BluetoothAddCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the board's identifier as the path has
// it. It names a board, not an agent.
func (c BluetoothAddCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.ID, 1) }
