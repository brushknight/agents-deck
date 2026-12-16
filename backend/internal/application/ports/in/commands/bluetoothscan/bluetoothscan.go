// Package bluetoothscan is the command that starts or stops looking for
// boards over Bluetooth.
package bluetoothscan

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// BluetoothScanCommand starts (On) or stops looking for boards nearby. It
// works on this computer only: no board or phone scans its radio.
type BluetoothScanCommand struct {
	On     bool
	Caller access.Caller // set by the transport
}

func (BluetoothScanCommand) Name() string            { return "POST /admin/v1/bluetooth/scan" }
func (BluetoothScanCommand) Need() access.Scope      { return access.Admin }
func (BluetoothScanCommand) Surface() access.Surface { return access.Local }
func (c BluetoothScanCommand) By() access.Caller     { return c.Caller }
