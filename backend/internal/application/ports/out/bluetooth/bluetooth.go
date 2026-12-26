// Package bluetooth is the port for Bluetooth on this computer, as the
// device service and the management API see it: whether it can be used,
// the boards seen nearby, adding one (the person types the code shown on
// the board) and letting one go. The adapter is the Deck Link adapter's
// Bluetooth uplinks (internal/infrastructure/decklink, bluetooth.go), over the carrier
// (infrastructure/ble); serve --demo has its own.
package bluetooth

import (
	"context"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// NotHere is what every Bluetooth call says on a computer without a helper.
const NotHere = "Bluetooth isn't available on this computer yet"

// Status is Bluetooth on this computer, for the management API.
type Status struct {
	Available bool   `json:"available"`     // boards can be scanned for and connected now
	Why       string `json:"why,omitempty"` // why not, in words
	// Helper: none (this computer has no Bluetooth helper) | starting |
	// running | restarting (it stopped; it is started again shortly).
	Helper    string `json:"helper"`
	Radio     string `json:"radio,omitempty"` // on | off | unauthorized | unsupported | resetting | unknown
	Scanning  bool   `json:"scanning"`
	Restarts  int    `json:"restarts,omitempty"`  // times the helper stopped and was started again
	LastError string `json:"lastError,omitempty"` // the helper's last problem
}

// Nearby is a board seen in a scan.
type Nearby struct {
	ID       string    `json:"id"`   // this computer's identifier for it
	Name     string    `json:"name"` // what it advertises: deck-<last 6 of its board id>
	RSSI     int       `json:"rssi,omitempty"`
	Board    string    `json:"board,omitempty"`   // from its Info: the catalog board
	BoardID  string    `json:"boardId,omitempty"` // its board id (what it says in Hello)
	Firmware string    `json:"firmware,omitempty"`
	Setup    bool      `json:"setup"` // not bonded to any computer: ready to be added
	HasInfo  bool      `json:"hasInfo"`
	Seen     time.Time `json:"seen"`
}

// LinkState is a board's Bluetooth link, for the device list.
type LinkState struct {
	ID    string    `json:"id"`
	State string    `json:"state"` // connected | connecting (waiting for it to come in range) | standing by (another uplink is in use) | not used (its preference) | off (Bluetooth isn't available)
	Uses  string    `json:"uses,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Problem: why the last attempt failed, until the board says Hello again
	// (the helper's words, such as "the board no longer knows this computer:
	// … remove it in System Settings, Bluetooth …").
	Problem string `json:"problem,omitempty"`
}

// Progress is told each step of adding a board: connect, passkey (only
// when the board is in setup), connected, done.
type Progress func(stage, message string)

// Radio is Bluetooth on this computer.
type Radio interface {
	Status() Status
	// Scan starts or stops looking for boards. Starting forgets the boards
	// seen before.
	Scan(on bool) error
	// Nearby lists the boards seen since the scan started, strongest first.
	Nearby() []Nearby
	// Seen is a board from the scan, by identifier.
	Seen(id string) (Nearby, bool)
	// Add connects to a board seen in the scan, lets the computer pair with
	// it, and makes it one of your boards with scope (the device service
	// binds and approves it).
	Add(ctx context.Context, id string, scope access.Scope, prog Progress) (devices.Device, error)
	// Forget drops a board: its link ends and the helper lets it go.
	Forget(id string)
}
