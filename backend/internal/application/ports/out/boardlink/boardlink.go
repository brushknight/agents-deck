// Package boardlink is the port for what the deck knows of its boards'
// Deck Link: the boards connected now and how, the registered USB ports and
// their state, an update over Wi-Fi as it goes, and the rules on uplinks and
// images that the boards page words. The adapter is internal/infrastructure/decklink, which
// keeps these names as its own; the management API reads them from here.
package boardlink

import (
	"errors"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// Transports a session runs on.
const (
	OverSerial = "serial" // USB serial (and `agentctl link sim`)
	OverWifi   = "wifi"   // TLS 1.3 on the network listener (GET /v1/link)
	OverBLE    = "ble"    // Bluetooth LE, paired with the passkey on the board's screen (bluetooth.go)
)

// LinkInfo is one connected board, for `agentctl link` and `agentctl devices`.
type LinkInfo struct {
	Board     string    `json:"board"`
	Transport string    `json:"transport"` // serial | wifi | ble
	Where     string    `json:"where"`     // the port, or the board's address
	Since     time.Time `json:"since"`
	Approved  bool      `json:"approved"`
	Net       *NetInfo  `json:"net,omitempty"` // what the board reports
	// DefaultWifi: what happened when the deck sent this board its default
	// network ("default lab: ok", "default lab: wrong password"…).
	DefaultWifi string `json:"defaultWifi,omitempty"`
	// UplinkNote: what went wrong sending the board its uplink preference.
	UplinkNote string `json:"uplinkNote,omitempty"`
}

// NetInfo is a board's NetStatus in words.
type NetInfo struct {
	Wifi    string `json:"wifi"` // WifiStateName
	SSID    string `json:"ssid,omitempty"`
	IP      string `json:"ip,omitempty"`
	RSSI    int    `json:"rssi,omitempty"`
	HasCert bool   `json:"hasCert"`
	// Bluetooth as the board reports it (BleStateName: not supported, in
	// setup, paired, connected; "" from firmware older than Bluetooth), and
	// the uplink preference it holds (auto, wifi, ble; "" without Bluetooth).
	BLE    string `json:"ble,omitempty"`
	Uplink string `json:"uplink,omitempty"`
}

// PortConfig is one registered serial port (config.json "link.ports").
type PortConfig struct {
	Path string `json:"path"`
	Baud int    `json:"baud,omitempty"` // default 115200
	// USB is the board's USB identity, "vid:pid:serial" (an ESP32 on its own
	// USB gives its MAC as the serial). The deck follows a registered board
	// to another path by it: macOS names a port after its place on the hub.
	// Empty for a port with no serial number; filled in when first seen.
	USB string `json:"usb,omitempty"`
}

// PortStatus is what `agentctl link` shows for a port.
type PortStatus struct {
	Path    string    `json:"path"`
	Baud    int       `json:"baud"`
	State   string    `json:"state"` // connected | waiting for the board | waiting for the board to take bytes | not plugged in | in use by <program> | error
	Board   string    `json:"board,omitempty"`
	Since   time.Time `json:"since,omitzero"`
	Problem string    `json:"problem,omitempty"`
}

// Errors from an offer of firmware over Wi-Fi, for the management API to
// word.
var (
	ErrNoFirmwareSource = errors.New("no firmware source: this service can't update boards over Wi-Fi")
	ErrNotConnected     = errors.New("the board isn't connected")
	ErrNotOnWifi        = errors.New("the board isn't on Wi-Fi: update it over the USB cable")
	ErrUpdating         = errors.New("the board is already updating")
)

// ErrOnBluetooth: the board is connected over Bluetooth only, and firmware
// isn't sent over Bluetooth. errors.Is(ErrOnBluetooth, ErrNotOnWifi) holds.
var ErrOnBluetooth error = onBluetooth{}

type onBluetooth struct{}

func (onBluetooth) Error() string {
	return "the board is connected over Bluetooth only, which is too slow for firmware: let it join Wi-Fi, or plug it in with a USB cable, to update it"
}
func (onBluetooth) Is(target error) bool { return target == ErrNotOnWifi }

// Firmware job states (FirmwareJob.State).
const (
	FirmwareOffered     = "offered"
	FirmwareDownloading = "downloading"
	FirmwareVerifying   = "verifying"
	FirmwareRestarting  = "restarting"
	FirmwareDone        = "done"        // the board came back with the new version
	FirmwareFailed      = "failed"      // the board kept its firmware
	FirmwareRefused     = "refused"     // the board didn't take the offer
	FirmwareRolledBack  = "rolled back" // it restarted, didn't reach the deck, and went back
)

// FirmwareJob is one board update over Wi-Fi.
type FirmwareJob struct {
	Device  string    `json:"device"`  // the board's name on the deck
	Board   string    `json:"board"`   // the image's board, e.g. "lilygo-t4-s3"
	Version string    `json:"version"` // the version offered
	From    string    `json:"from"`    // what it ran when offered
	State   string    `json:"state"`
	Percent int       `json:"percent"`
	Error   string    `json:"error,omitempty"`
	Started time.Time `json:"started"`
	Updated time.Time `json:"updated"`
}

// Active: not finished yet.
func (j FirmwareJob) Active() bool {
	switch j.State {
	case FirmwareOffered, FirmwareDownloading, FirmwareVerifying, FirmwareRestarting:
		return true
	}
	return false
}

// MaxAppImage is an app slot's size on the released boards (6.25 MB).
const MaxAppImage = 0x640000

// knownTypes: boards whose firmware reports a type other than the board's
// folder name (firmware/devices/<board>).
var knownTypes = map[string][]string{
	"lilygo-t4-s3": {"t4s3-panel"}, // it keeps the earlier firmware's type
}

// KnownTypes is the Hello types board's firmware reports when it isn't the
// board's own name (nil: its name).
func KnownTypes(board string) []string { return knownTypes[board] }

// BoardOfType is the firmware/devices folder whose firmware says Hello as
// typ, when the release catalog can't say: the boards that kept an older
// type (knownTypes), else the type itself.
func BoardOfType(typ string) string {
	for board, types := range knownTypes {
		for _, t := range types {
			if t == typ {
				return board
			}
		}
	}
	return typ
}

// Uplink preferences (devices.Device.Uplink; "" is auto).
const (
	UplinkAuto = "auto"
	UplinkWifi = "wifi"
	UplinkBLE  = "ble"
)

// ValidUplink reports whether p is a preference the deck knows.
func ValidUplink(p string) bool {
	return p == "" || p == UplinkAuto || p == UplinkWifi || p == UplinkBLE
}

// UplinkOrder is the transports a preference uses, best first.
func UplinkOrder(pref string) []string {
	switch pref {
	case UplinkWifi:
		return []string{OverSerial, OverWifi}
	case UplinkBLE:
		return []string{OverSerial, OverBLE}
	}
	return []string{OverSerial, OverWifi, OverBLE}
}

// UplinkAllowed reports whether the board's preference lets transport carry
// its session at all: Bluetooth under wifi only for setup (no Wi-Fi
// certificate yet), Wi-Fi never under ble.
func UplinkAllowed(d devices.Device, transport string) bool {
	for _, t := range UplinkOrder(d.Uplink) {
		if t == transport {
			return true
		}
	}
	return transport == OverBLE && d.Uplink == UplinkWifi && d.CertSerial == ""
}
