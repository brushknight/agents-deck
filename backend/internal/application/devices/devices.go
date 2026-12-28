// Package devices is the registry of everything paired with the deck: network
// devices (the desk panel; later a phone) that hold a client certificate, and
// serial boards on Deck Link. Each has a name, a scope and can be revoked.
package devices

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/statefile"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Kinds of device.
const (
	Network = "network" // TLS with a client certificate (panel, phone)
	Serial  = "serial"  // Deck Link over USB serial
	Node    = "node"    // another machine of the workspace (multi-node): TLS with a client certificate, /node/v1 too
)

// NodeJoinScope is the scope a machine gets when it joins: all machines of
// a workspace are trusted, so full control at once (start, stop and move
// agents). Making it Act instead changes nothing else.
var NodeJoinScope = access.Admin

// Device is one registry entry.
type Device struct {
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	Scope    access.Scope `json:"scope"`
	Created  time.Time    `json:"created"`
	LastSeen time.Time    `json:"lastSeen,omitzero"`
	Revoked  bool         `json:"revoked,omitempty"`

	// As is who the device stands for when it is not itself: an MCP
	// client's token and the agent it calls from. Never saved.
	As access.Caller `json:"-"`

	// The client certificate's serial number and SHA-256: network devices,
	// and serial boards paired for Wi-Fi (Deck Link CertRequest).
	CertSerial      string `json:"certSerial,omitempty"`
	CertFingerprint string `json:"certFingerprint,omitempty"`
	// NodeCA is a machine's own CA (kind node), its SHA-256: another
	// machine of the same name can't replace it (AddNode).
	NodeCA string `json:"nodeCA,omitempty"`

	// Serial boards: what they report in Hello, and whether you approved them.
	BoardID  string `json:"boardId,omitempty"`  // stable id (MAC or USB serial number)
	Type     string `json:"type,omitempty"`     // device type, e.g. "oled-tile"
	Firmware string `json:"firmware,omitempty"` // firmware version
	Approved bool   `json:"approved,omitempty"`
	// WifiOwn: the board was given its own network (`agentctl link wifi
	// <board> --ssid`, or told to forget it): the deck's default network
	// doesn't replace it. `--use-default` clears it. No password is kept.
	WifiOwn bool `json:"wifiOwn,omitempty"`
	// Bluetooth (bluetooth.go): this computer's identifier for the board over
	// Bluetooth, set when you add it there; and which uplink it prefers.
	BLE    string `json:"ble,omitempty"`
	Uplink string `json:"uplink,omitempty"` // auto ("") | wifi | ble
	// Motion: the board has a motion sensor (Hello input INPUT_MOTION), so
	// it can be the magic trick's receiver.
	Motion bool `json:"motion,omitempty"`
}

// Caller is the device as a caller on the bus, on the network side (the TLS
// listener, Deck Link, MCP, Telegram, another machine): its name, or the
// caller it stands for (As), with its own scope.
func (d Device) Caller() access.Caller {
	by := d.As
	if by.Kind == 0 {
		by = access.Caller{Kind: access.KindDevice, Name: d.Name}
	}
	return by.Holding(d.Scope, access.Network)
}

// Active: may connect right now.
func (d Device) Active() bool { return !d.Revoked && (d.Kind != Serial || d.Approved) }

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// reservedNames are what the deck calls itself as a caller: this computer
// (the CLI, the menu bar app), the dashboard, and the Telegram bridges.
var reservedNames = []string{"local", "web", "telegram"}

// Reserved says whether n is a name the deck keeps for itself: local, web
// or telegram in any case, or an MCP token's "mcp:<name>". A device or a
// machine called that could be taken for the deck.
func Reserved(n string) bool {
	l := strings.ToLower(strings.TrimSpace(n))
	return slices.Contains(reservedNames, l) || strings.HasPrefix(l, "mcp:")
}

// ErrReservedName: a name the deck keeps for itself (Reserved).
var ErrReservedName = errors.New(`"local", "web", "telegram" and names starting with "mcp:" are kept for the deck itself: pick another name`)

// ReservedWarning is the line shown and logged for a device or machine
// saved under a reserved name before the names were kept: it keeps working.
func ReservedWarning(name string) string {
	return fmt.Sprintf("%q is a name kept for the deck itself: it still works, but pair or join it again under another name", name)
}

// ValidName: lowercase letters, digits and dashes, up to 32, and not a
// name the deck keeps for itself (Reserved).
func ValidName(n string) error {
	if Reserved(n) {
		return fmt.Errorf("%q: %w", n, ErrReservedName)
	}
	if !nameRe.MatchString(n) {
		return errors.New("device names are lowercase letters, digits and dashes (up to 32), e.g. desk-panel")
	}
	return nil
}

var ErrUnknown = errors.New("no such device")

// Registry is devices.json, guarded for concurrent use. Files reads and
// writes it (filestore.JSON in the deck) and must be set.
type Registry struct {
	Path  string
	Files statefile.Store

	mu      sync.Mutex
	loaded  bool
	devices map[string]*Device
	codes   map[string]pairCode
	seenAt  map[string]time.Time // last saved LastSeen, to save at most once a minute
	set     Settings
}

// Settings are the registry's own: how new boards are let in. They live
// next to devices.json, in devices-settings.json.
type Settings struct {
	AutoApprove AutoApprove `json:"autoApprove"`
	Magic       Magic       `json:"magic"`
}

// Magic is the magic trick: a knock on the receiver (a board with a motion
// sensor) takes the agents the giver (any screen) shows, the next knock gives
// them back. Off by default. The corners say where tiles fly: on the giver
// out to GiverLeave and back in from GiverArrive, on the receiver in from
// ReceiverArrive and out to ReceiverLeave.
type Magic struct {
	On             bool   `json:"on"`
	Giver          string `json:"giver"`
	Receiver       string `json:"receiver"`
	GiverLeave     string `json:"giverLeave"`
	GiverArrive    string `json:"giverArrive"`
	ReceiverArrive string `json:"receiverArrive"`
	ReceiverLeave  string `json:"receiverLeave"`
}

// Corners a tile can fly to or from.
var Corners = []string{"top-left", "top-right", "bottom-left", "bottom-right"}

// WithDefaults fills the corners left empty: the giver's tiles leave to
// the bottom-left and come back from the top-left; the receiver's arrive
// from the top-right and leave to the bottom-right.
func (m Magic) WithDefaults() Magic {
	def := func(v *string, d string) {
		if *v == "" {
			*v = d
		}
	}
	def(&m.GiverLeave, "bottom-left")
	def(&m.GiverArrive, "top-left")
	def(&m.ReceiverArrive, "top-right")
	def(&m.ReceiverLeave, "bottom-right")
	return m
}

// AutoApprove: a new board saying Hello on a registered USB port (`agentctl
// link add`) is approved at once with Scope. Plugging a board into this Mac
// counts as the owner's consent. Never over Wi-Fi or the network listener,
// and never a revoked board.
type AutoApprove struct {
	USB   bool         `json:"usb"`
	Scope access.Scope `json:"scope"`
}

// DefaultSettings: boards plugged in over USB are approved with scope act.
func DefaultSettings() Settings {
	return Settings{AutoApprove: AutoApprove{USB: true, Scope: access.Act}}
}

func (r *Registry) settingsPath() string {
	return strings.TrimSuffix(r.Path, ".json") + "-settings.json"
}

type pairCode struct {
	name    string
	scope   access.Scope
	expires time.Time
}

func (r *Registry) load() {
	if r.loaded {
		return
	}
	r.loaded = true
	r.devices = map[string]*Device{}
	r.codes = map[string]pairCode{}
	r.seenAt = map[string]time.Time{}
	var list []*Device
	devErr := r.Files.ReadJSON(r.Path, &list) // none yet, or set aside (the store logs it)
	for _, d := range list {
		r.devices[d.Name] = d
		if Reserved(d.Name) { // saved before the names were kept: it keeps working
			log.Printf("devices: %s", ReservedWarning(d.Name))
		}
	}
	r.set = DefaultSettings()
	setErr := r.Files.ReadJSON(r.settingsPath(), &r.set)
	if r.set.AutoApprove.Scope != access.View && r.set.AutoApprove.Scope != access.Act {
		r.set.AutoApprove.Scope = access.Act
	}
	if errors.Is(devErr, statefile.ErrSetAside) || errors.Is(setErr, statefile.ErrSetAside) {
		// A broken file never widens access: without the list, a revoked
		// board would look new, and without the settings, auto-approve would
		// be back on. USB auto-approve stays off, saved, until the owner turns
		// it on again.
		r.set.AutoApprove.USB = false
		if err := r.saveSettings(r.set); err != nil {
			log.Printf("devices: saving USB auto-approve off: %v", err)
		}
		log.Printf("devices: a device file was set aside: USB auto-approve is off until you turn it on again")
	}
}

// Settings returns the registry's settings.
func (r *Registry) Settings() Settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	return r.set
}

// SetAutoApprove turns approving boards plugged in over USB on or off, and
// sets the scope they get: view or act (admin is always given by hand).
func (r *Registry) SetAutoApprove(on bool, scope access.Scope) error {
	if scope != access.View && scope != access.Act {
		return errors.New("boards approved automatically get view or act; admin is given by hand (agentctl devices scope)")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	next := r.set
	next.AutoApprove = AutoApprove{USB: on, Scope: scope}
	return r.saveSettings(next)
}

// SetMagic stores the magic trick's settings. When it is on, the giver and
// the receiver must be two different devices you have, and the receiver one
// with a motion sensor.
func (r *Registry) SetMagic(m Magic) error {
	m = m.WithDefaults()
	for _, c := range []string{m.GiverLeave, m.GiverArrive, m.ReceiverArrive, m.ReceiverLeave} {
		if !slices.Contains(Corners, c) {
			return fmt.Errorf("corner %q: use top-left, top-right, bottom-left or bottom-right", c)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if m.On {
		g, r2 := r.devices[m.Giver], r.devices[m.Receiver]
		switch {
		case g == nil || g.Revoked:
			return fmt.Errorf("giver %q: not a device here (agentctl devices)", m.Giver)
		case r2 == nil || r2.Revoked:
			return fmt.Errorf("receiver %q: not a device here (agentctl devices)", m.Receiver)
		case m.Giver == m.Receiver:
			return errors.New("the giver and the receiver must be two different devices")
		case !r2.Motion:
			return fmt.Errorf("%s has no motion sensor: the receiver is taken by a knock, so it needs one", m.Receiver)
		}
	}
	next := r.set
	next.Magic = m
	return r.saveSettings(next)
}

// SetMotion notes whether a board has a motion sensor (from its Hello).
func (r *Registry) SetMotion(name string, on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if d := r.devices[name]; d != nil && d.Motion != on {
		d.Motion = on
		_ = r.save()
	}
}

func (r *Registry) saveSettings(next Settings) error {
	if err := r.Files.WriteJSON(r.settingsPath(), next); err != nil {
		return err
	}
	r.set = next
	return nil
}

// AutoApproveUSB approves a board that said Hello on a registered USB port,
// when the setting is on and the board has never been approved: a revoked
// board stays revoked until `agentctl devices approve`. It returns the entry
// and whether it approved it just now.
func (r *Registry) AutoApproveUSB(name string) (Device, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	d, ok := r.devices[name]
	if !ok {
		return Device{}, false, ErrUnknown
	}
	if !r.set.AutoApprove.USB || d.Kind != Serial || d.Approved || d.Revoked {
		return *d, false, nil
	}
	d.Approved, d.Scope = true, r.set.AutoApprove.Scope
	if err := r.save(); err != nil {
		d.Approved, d.Scope = false, access.View
		return *d, false, err
	}
	return *d, true, nil
}

func (r *Registry) save() error {
	list := make([]*Device, 0, len(r.devices))
	for _, d := range r.devices {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return r.Files.WriteJSON(r.Path, list)
}

// List returns every device, sorted by name.
func (r *Registry) List() []Device {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	out := make([]Device, 0, len(r.devices))
	for _, d := range r.devices {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Get(name string) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	d, ok := r.devices[name]
	if !ok {
		return Device{}, false
	}
	return *d, true
}

// AddNetwork records a network device's new certificate. Pairing a name again
// replaces its certificate (the old one stops working).
func (r *Registry) AddNetwork(name string, scope access.Scope, certSerial, certFingerprint string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if d, ok := r.devices[name]; ok && d.Kind != Network {
		return fmt.Errorf("%q is a %s device: pick another name", name, d.Kind)
	}
	r.devices[name] = &Device{Name: name, Kind: Network, Scope: scope, Created: time.Now().UTC(),
		CertSerial: certSerial, CertFingerprint: certFingerprint}
	return r.save()
}

// AddNode records a machine that joined (kind node) with the certificate
// this machine's CA signed for it, and the machine's own CA (nodeCA, its
// SHA-256). A name already used by another kind of device is refused, and
// so is a node of that name with another CA (ErrOtherNode): another machine
// can't take a linked machine's place. The same machine joining again (the
// same CA: a retry of its join) replaces the certificate and keeps the scope
// it had. A node from before CAs were kept has none (BackfillNodeCA fills it
// in at start): it is replaced, and keeps its scope too.
func (r *Registry) AddNode(name string, scope access.Scope, certSerial, certFingerprint, nodeCA string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	d, ok := r.devices[name]
	switch {
	case ok && d.Kind != Node:
		return fmt.Errorf("a %s device is already called %q here: rename one of them", d.Kind, name)
	case ok && d.NodeCA != "" && d.NodeCA != nodeCA:
		return fmt.Errorf("%w: %q is linked here already, with another CA; remove it first (agentctl machines remove %s)", ErrOtherNode, name, name)
	case ok:
		scope = d.Scope // narrowed by hand: a join again doesn't widen it
	}
	r.devices[name] = &Device{Name: name, Kind: Node, Scope: scope, Created: time.Now().UTC(),
		CertSerial: certSerial, CertFingerprint: certFingerprint, NodeCA: nodeCA}
	return r.save()
}

// BackfillNodeCA records a node's CA (its SHA-256) when its entry has none
// (written before CAs were kept). An entry with a CA keeps it. changed: it
// was filled in.
func (r *Registry) BackfillNodeCA(name, nodeCA string) (changed bool, err error) {
	if nodeCA == "" {
		return false, nil
	}
	err = r.update(name, func(d *Device) error {
		if d.Kind == Node && d.NodeCA == "" {
			d.NodeCA, changed = nodeCA, true
		}
		return nil
	})
	if errors.Is(err, ErrUnknown) {
		return false, nil
	}
	return changed, err
}

// ErrOtherNode: a machine of that name is linked already, with another CA.
var ErrOtherNode = errors.New("another machine has this name here")

// ByCertSerial finds the device holding a certificate: a network device, or
// a serial board paired for Wi-Fi. ok is false unless it is active (a board
// must be approved).
func (r *Registry) ByCertSerial(serial string) (Device, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if serial == "" {
		return Device{}, false
	}
	for _, d := range r.devices {
		if d.CertSerial == serial {
			return *d, d.Active()
		}
	}
	return Device{}, false
}

// SetBoardCert records a serial board's new client certificate, for Wi-Fi.
// The board must be approved; its previous certificate stops working.
func (r *Registry) SetBoardCert(name, certSerial, certFingerprint string) error {
	return r.update(name, func(d *Device) error {
		if d.Kind != Serial {
			return fmt.Errorf("%s is a %s device: only serial boards pair over Deck Link", name, d.Kind)
		}
		if !d.Active() {
			return fmt.Errorf("%s isn't approved: agentctl devices approve %s", name, name)
		}
		d.CertSerial, d.CertFingerprint = certSerial, certFingerprint
		return nil
	})
}

// ClearBoardCert forgets a serial board's certificate: it can't connect over
// Wi-Fi until it pairs again over USB (which it does by itself when it's
// plugged in and approved).
func (r *Registry) ClearBoardCert(name string) error {
	return r.update(name, func(d *Device) error {
		if d.Kind != Serial {
			return fmt.Errorf("%s is a %s device: pair it again with agentctl pair", name, d.Kind)
		}
		d.CertSerial, d.CertFingerprint = "", ""
		return nil
	})
}

// Board registers a serial board that said Hello. A new board is added
// unapproved (scope view), named from its type and id; a known one gets its
// type and firmware refreshed. It returns the entry.
func (r *Registry) Board(boardID, typ, firmware string) (Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	for _, d := range r.devices {
		if d.Kind == Serial && d.BoardID == boardID {
			if d.Type != typ || d.Firmware != firmware {
				d.Type, d.Firmware = typ, firmware
				_ = r.save()
			}
			return *d, nil
		}
	}
	name := boardName(typ, boardID)
	for i := 2; r.devices[name] != nil; i++ {
		name = fmt.Sprintf("%s-%d", boardName(typ, boardID), i)
	}
	d := &Device{Name: name, Kind: Serial, Scope: access.View, Created: time.Now().UTC(), BoardID: boardID, Type: typ, Firmware: firmware}
	r.devices[name] = d
	return *d, r.save()
}

// boardName: "oled-tile-3fa9c1" from the type and the id's last characters.
func boardName(typ, id string) string {
	clean := func(s string) string {
		s = strings.ToLower(s)
		var b strings.Builder
		for _, c := range s {
			switch {
			case c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-':
				b.WriteRune(c)
			case c == ' ' || c == '_':
				b.WriteRune('-')
			}
		}
		return b.String()
	}
	t, i := clean(typ), strings.ReplaceAll(clean(id), "-", "")
	if t == "" {
		t = "board"
	}
	if len(t) > 32 { // Hello.type's limit in link.options
		t = t[:32]
	}
	t = strings.Trim(t, "-")
	if t == "" {
		t = "board"
	}
	if len(i) > 8 { // a long id (a MAC): its last 6 characters
		i = i[len(i)-6:]
	}
	n := t
	if i != "" {
		n = t + "-" + i
	}
	if Reserved(n) { // a board picks its own type: it can't pick the deck's names
		n = "board-" + n
	}
	return n
}

// Approve lets a serial board connect.
func (r *Registry) Approve(name string) error {
	return r.update(name, func(d *Device) error {
		if d.Kind != Serial {
			return fmt.Errorf("%s is a %s device: only serial boards need approval", name, d.Kind)
		}
		d.Approved, d.Revoked = true, false
		return nil
	})
}

// Revoke cuts a device off at once (its certificate or board id stops
// working). A board also loses its Wi-Fi certificate for good: approved
// again, it pairs again over USB.
func (r *Registry) Revoke(name string) error {
	return r.update(name, func(d *Device) error {
		d.Revoked = true
		if d.Kind == Serial {
			d.CertSerial, d.CertFingerprint = "", ""
			d.BLE = "" // and its Bluetooth link: added again, it pairs again
		}
		return nil
	})
}

// Reinstate lets a revoked machine (kind node) in again with the
// certificate it has: a machine held after its introducer was removed,
// confirmed by an admin here.
func (r *Registry) Reinstate(name string) error {
	return r.update(name, func(d *Device) error {
		if d.Kind != Node {
			return fmt.Errorf("%s is a %s device: only machines are let back this way", name, d.Kind)
		}
		d.Revoked = false
		return nil
	})
}

// SetWifiOwn records whether a board keeps its own Wi-Fi network (see
// Device.WifiOwn).
func (r *Registry) SetWifiOwn(name string, own bool) error {
	return r.update(name, func(d *Device) error {
		if d.Kind != Serial {
			return fmt.Errorf("%s is a %s device: only serial boards take Wi-Fi credentials", name, d.Kind)
		}
		d.WifiOwn = own
		return nil
	})
}

// SetScope changes what a device may do.
func (r *Registry) SetScope(name string, s access.Scope) error {
	return r.update(name, func(d *Device) error { d.Scope = s; return nil })
}

// Remove forgets a device entirely.
func (r *Registry) Remove(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	if _, ok := r.devices[name]; !ok {
		return ErrUnknown
	}
	delete(r.devices, name)
	return r.save()
}

func (r *Registry) update(name string, fn func(*Device) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	d, ok := r.devices[name]
	if !ok {
		return ErrUnknown
	}
	if err := fn(d); err != nil {
		return err
	}
	return r.save()
}

// Seen notes a device's activity (saved at most once a minute).
func (r *Registry) Seen(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	d, ok := r.devices[name]
	if !ok {
		return
	}
	now := time.Now().UTC()
	d.LastSeen = now
	if now.Sub(r.seenAt[name]) > time.Minute {
		r.seenAt[name] = now
		_ = r.save()
	}
}

// PairingCodeTTL is how long a one-time pairing code works.
const PairingCodeTTL = 2 * time.Minute

// NewPairingCode returns a one-time code that lets a device ask for a
// certificate under name, with scope.
func (r *Registry) NewPairingCode(name string, scope access.Scope, code string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	now := time.Now()
	for c, p := range r.codes {
		if now.After(p.expires) {
			delete(r.codes, c)
		}
	}
	r.codes[code] = pairCode{name: name, scope: scope, expires: now.Add(PairingCodeTTL)}
	return nil
}

// RedeemPairingCode spends a code: the name and scope it was issued for.
func (r *Registry) RedeemPairingCode(code string, equal func(a, b string) bool) (string, access.Scope, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	for c, p := range r.codes {
		if equal(c, code) {
			delete(r.codes, c)
			if time.Now().After(p.expires) {
				return "", "", false
			}
			return p.name, p.scope, true
		}
	}
	return "", "", false
}
