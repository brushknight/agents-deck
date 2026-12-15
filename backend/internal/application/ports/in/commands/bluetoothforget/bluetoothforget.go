// Package bluetoothforget is the command that lets a board go over
// Bluetooth: its link ends and the helper forgets it.
package bluetoothforget

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// BluetoothForgetCommand forgets the board with this computer's identifier
// ID. It works on this computer only. The computer's own bond stays until
// it is removed in its Bluetooth settings.
type BluetoothForgetCommand struct {
	ID     string
	Caller access.Caller // set by the transport
}

// Name: it has no route. Revoking or removing a board added over Bluetooth
// forgets it (the Bluetooth uplinks see it go), as does an add that failed.
func (BluetoothForgetCommand) Name() string            { return "bluetooth forget" }
func (BluetoothForgetCommand) Need() access.Scope      { return access.Admin }
func (BluetoothForgetCommand) Surface() access.Surface { return access.Local }
func (c BluetoothForgetCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the board's identifier.
func (c BluetoothForgetCommand) Action() string { return "bluetooth forget " + c.ID }
