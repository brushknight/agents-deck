package device

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothforget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothscan"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// radio is Bluetooth with made-up boards nearby: it records every call.
type radio struct {
	st     bluetooth.Status
	nearby []bluetooth.Nearby
	calls  []string
	added  devices.Device
}

func (r *radio) Status() bluetooth.Status { return r.st }
func (r *radio) Scan(on bool) error {
	r.calls = append(r.calls, "scan "+map[bool]string{true: "on", false: "off"}[on])
	if on && !r.st.Available {
		return errors.New(r.st.Why)
	}
	return nil
}
func (r *radio) Nearby() []bluetooth.Nearby { return r.nearby }
func (r *radio) Seen(id string) (bluetooth.Nearby, bool) {
	r.calls = append(r.calls, "seen "+id)
	for _, n := range r.nearby {
		if n.ID == id {
			return n, true
		}
	}
	return bluetooth.Nearby{}, false
}
func (r *radio) Add(_ context.Context, id string, scope devices.Scope, prog bluetooth.Progress) (devices.Device, error) {
	r.calls = append(r.calls, "add "+id+" "+string(scope))
	prog("done", "added")
	return r.added, nil
}
func (r *radio) Forget(id string) { r.calls = append(r.calls, "forget "+id) }

const (
	periphA = "6B1F2C3D-0000-4000-8000-0000000000B1"
	periphB = "6B1F2C3D-0000-4000-8000-0000000000B2"
	boardA  = "AA:BB:CC:00:00:B1"
)

func onRadio() *radio {
	return &radio{st: bluetooth.Status{Available: true, Helper: "running", Radio: "on"},
		nearby: []bluetooth.Nearby{{ID: periphA, Name: "deck-0000b1", Board: "round", BoardID: boardA, Setup: true, HasInfo: true}}}
}

// btFixture is the device service with a radio, on a bus that records
// its audit lines.
func btFixture(t *testing.T, r *radio) (*fixture, *bus.Bus, *busLines) {
	t.Helper()
	f := newFixture(t, false)
	f.svc.d.Radio = func() bluetooth.Radio {
		if r == nil {
			return nil
		}
		return r
	}
	lines := &busLines{}
	b := bus.New(nil, lines, nil)
	RegisterBluetooth(b, f.svc)
	return f, b, lines
}

// busLines are the bus's audit lines: who, action, and the error.
type busLines struct{ lines []string }

func (a *busLines) Command(_ context.Context, by access.Caller, action string, err error) {
	l := by.String() + " " + action
	if err != nil {
		l += ": " + err.Error()
	}
	a.lines = append(a.lines, l)
}

var thisComputer = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)

func TestBluetoothCommandsAreLocalAndAdmin(t *testing.T) {
	_, b, _ := btFixture(t, onRadio())
	ms := b.Messages()
	if len(ms) != 3 {
		t.Fatalf("%d commands, want scan, add and forget", len(ms))
	}
	for _, m := range ms {
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s: needs %s on %v, want admin on this computer only", m.Name(), m.Need(), m.Surface())
		}
	}
}

// Scan, add and forget from the network are refused, whatever the scope,
// and so is a caller on this computer without admin. Each refusal is one
// audit line, and the radio is never touched.
func TestBluetoothRefusedFromTheNetwork(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		by    access.Caller
		local bool // refused as local-only
		ok    bool
	}{
		{"board with admin", access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network), true, false},
		{"token with admin", access.Token("ci", "").Holding(access.Admin, access.Network), true, false},
		{"board with act", access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Act, access.Network), false, false},
		{"no listener checked it", access.Caller{}, false, false},
		{"this computer with act", access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local), false, false},
		{"this computer", thisComputer, false, true},
		{"the dashboard", access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local), false, true},
	} {
		r := onRadio()
		_, b, a := btFixture(t, r)
		_, err1 := bus.Send[bluetoothscan.BluetoothScanCommand, struct{}](ctx, b, bluetoothscan.BluetoothScanCommand{On: true, Caller: c.by})
		_, err2 := bus.Send[bluetoothadd.BluetoothAddCommand, Pairing](ctx, b, bluetoothadd.BluetoothAddCommand{ID: periphA, Caller: c.by})
		_, err3 := bus.Send[bluetoothforget.BluetoothForgetCommand, struct{}](ctx, b, bluetoothforget.BluetoothForgetCommand{ID: periphA, Caller: c.by})
		for _, err := range []error{err1, err2, err3} {
			switch {
			case c.ok && err != nil:
				t.Errorf("%s: %v", c.name, err)
			case !c.ok && !errors.Is(err, apperrors.ErrForbidden) && !errors.Is(err, apperrors.ErrLocalOnly):
				t.Errorf("%s: not refused: %v", c.name, err)
			case !c.ok && c.local != errors.Is(err, apperrors.ErrLocalOnly):
				t.Errorf("%s: %v", c.name, err)
			}
		}
		if len(a.lines) != 3 {
			t.Errorf("%s: %d audit lines, want one per command: %q", c.name, len(a.lines), a.lines)
		}
		want := []string{"POST /admin/v1/bluetooth/scan", "POST /admin/v1/bluetooth/boards/" + periphA + "/add", "bluetooth forget " + periphA}
		for i, l := range a.lines {
			if i < len(want) && !strings.HasPrefix(l, c.by.String()+" "+want[i]) {
				t.Errorf("%s: audit line %q, want %q", c.name, l, want[i])
			}
		}
		if !c.ok && len(r.calls) != 0 {
			t.Errorf("%s: the radio was used: %q", c.name, r.calls)
		}
		if c.ok && strings.Join(r.calls, ",") != "scan on,seen "+periphA+",forget "+periphA {
			t.Errorf("%s: radio calls %q", c.name, r.calls)
		}
	}
}

func scan(b *bus.Bus, on bool) error {
	_, err := bus.Send[bluetoothscan.BluetoothScanCommand, struct{}](context.Background(), b, bluetoothscan.BluetoothScanCommand{On: on, Caller: thisComputer})
	return err
}

func add(b *bus.Bus, id, scope string) (Pairing, error) {
	return bus.Send[bluetoothadd.BluetoothAddCommand, Pairing](context.Background(), b, bluetoothadd.BluetoothAddCommand{ID: id, Scope: scope, Caller: thisComputer})
}

func TestBluetoothScan(t *testing.T) {
	_, none, _ := btFixture(t, nil)
	if err := scan(none, false); err != nil {
		t.Errorf("stopping with no Bluetooth: %v", err)
	}
	if err := scan(none, true); !errors.Is(err, apperrors.ErrUnavailable) || err.Error() != bluetooth.NotHere {
		t.Errorf("no Bluetooth: %v", err)
	}
	off := onRadio()
	off.st = bluetooth.Status{Helper: "running", Radio: "off", Why: "Bluetooth is off"}
	_, b, _ := btFixture(t, off)
	if err := scan(b, true); !errors.Is(err, apperrors.ErrUnavailable) || err.Error() != "Bluetooth is off" {
		t.Errorf("radio off: %v", err)
	}
	r := onRadio()
	_, b, _ = btFixture(t, r)
	if err := scan(b, true); err != nil {
		t.Fatal(err)
	}
	if err := scan(b, false); err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.calls, ",") != "scan on,scan off" {
		t.Errorf("calls: %q", r.calls)
	}
}

// Adding: view or act, never admin; the default is the scope new boards
// get; the board must be nearby and Bluetooth on. Run pairs with the
// scope the command let through.
func TestBluetoothAdd(t *testing.T) {
	r := onRadio()
	r.added = devices.Device{Name: "round-0000b1"}
	f, b, _ := btFixture(t, r)
	if _, err := f.svc.SetAutoApprove("local", true, "view"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id, scope string
		want      devices.Scope
		kind      error
		text      string
	}{
		{periphA, "", devices.View, nil, ""},
		{periphA, "act", devices.Act, nil, ""},
		{periphA, "view", devices.View, nil, ""},
		{periphA, "admin", "", apperrors.ErrInvalid, "a board added over Bluetooth gets view or act; admin is given by hand"},
		{periphA, "root", "", apperrors.ErrInvalid, "a board added over Bluetooth gets view or act; admin is given by hand"},
		{periphB, "act", "", apperrors.ErrMissing, "no such board nearby: scan first"},
	} {
		p, err := add(b, c.id, c.scope)
		if c.kind != nil {
			if !errors.Is(err, c.kind) || err.Error() != c.text {
				t.Errorf("%s %q: %v", c.id, c.scope, err)
			}
			continue
		}
		if err != nil || p.Scope != c.want || p.ID != c.id || p.Board.Name != "deck-0000b1" {
			t.Errorf("%s %q: %+v %v", c.id, c.scope, p, err)
			continue
		}
		var stages []string
		d, err := p.Run(context.Background(), func(stage, _ string) { stages = append(stages, stage) })
		if err != nil || d.Name != "round-0000b1" || strings.Join(stages, ",") != "done" {
			t.Errorf("run: %+v %v %v", d, err, stages)
		}
		if last := r.calls[len(r.calls)-1]; last != "add "+c.id+" "+string(c.want) {
			t.Errorf("paired as %q, want scope %s", last, c.want)
		}
	}

	// Bluetooth off, or none at all.
	off := onRadio()
	off.st = bluetooth.Status{Helper: "starting", Why: "the Bluetooth helper is starting"}
	_, b, _ = btFixture(t, off)
	if _, err := add(b, periphA, "act"); !errors.Is(err, apperrors.ErrUnavailable) || err.Error() != "the Bluetooth helper is starting" {
		t.Errorf("off: %v", err)
	}
	_, none, _ := btFixture(t, nil)
	if _, err := add(none, periphA, "admin"); !errors.Is(err, apperrors.ErrUnavailable) || err.Error() != bluetooth.NotHere {
		t.Errorf("none: %v", err)
	}
}

func TestBluetoothForget(t *testing.T) {
	r := onRadio()
	_, b, _ := btFixture(t, r)
	if _, err := bus.Send[bluetoothforget.BluetoothForgetCommand, struct{}](context.Background(), b,
		bluetoothforget.BluetoothForgetCommand{ID: periphA, Caller: thisComputer}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.calls, ",") != "forget "+periphA {
		t.Errorf("calls: %q", r.calls)
	}
	_, none, _ := btFixture(t, nil)
	if _, err := bus.Send[bluetoothforget.BluetoothForgetCommand, struct{}](context.Background(), none,
		bluetoothforget.BluetoothForgetCommand{ID: periphA, Caller: thisComputer}); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Errorf("no Bluetooth: %v", err)
	}
}

// What a board added over Bluetooth becomes: bound to the identifier,
// approved with the scope asked for, and two audit lines (one when it was
// approved before).
func TestAddBluetooth(t *testing.T) {
	f := newFixture(t, false)
	d, err := f.reg.Board(boardA, "round", "0.4.0")
	if err != nil {
		t.Fatal(err)
	}
	nd, err := f.svc.AddBluetooth(d, periphA, devices.View, "its Hello over the encrypted link")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := f.reg.Get(d.Name)
	if nd.BLE != periphA || got.BLE != periphA || !got.Approved || got.Scope != devices.View || nd.Scope != devices.View {
		t.Fatalf("stored: %+v, returned %+v", got, nd)
	}
	want := []devices.AuditEntry{
		{Device: d.Name, Action: "approve", Status: 200, Detail: "added over Bluetooth with the passkey on its screen, scope view"},
		{Device: "local", Action: "bluetooth add " + d.Name, Status: 200, Detail: "board id " + boardA + ", confirmed by its Hello over the encrypted link"},
	}
	if len(*f.audit) != 2 || (*f.audit)[0] != want[0] || (*f.audit)[1] != want[1] {
		t.Fatalf("audit: %+v", *f.audit)
	}
	// Again, approved already: its scope stays, one line.
	*f.audit = nil
	if nd, err = f.svc.AddBluetooth(got, periphB, devices.Act, "its USB session (NetStatus: Bluetooth connected)"); err != nil {
		t.Fatal(err)
	}
	if nd.BLE != periphB || nd.Scope != devices.View || len(*f.audit) != 1 || (*f.audit)[0].Action != "bluetooth add "+d.Name {
		t.Fatalf("again: %+v %+v", nd, *f.audit)
	}
	// An unknown board is never bound.
	if _, err := f.svc.AddBluetooth(devices.Device{Name: "round-ffffff"}, periphA, devices.Act, "x"); err == nil {
		t.Fatal("an unknown board was bound")
	}
}

// AddBluetooth itself gives view or act only: admin (or no scope) is
// refused whoever calls it, and the board is neither bound nor approved,
// with no audit line.
func TestAddBluetoothNeverAdmin(t *testing.T) {
	for _, sc := range []devices.Scope{devices.Admin, "", "root"} {
		f := newFixture(t, false)
		d, err := f.reg.Board(boardA, "round", "0.4.0")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.AddBluetooth(d, periphA, sc, "x"); err == nil || err.Error() != BluetoothScope(sc).Error() {
			t.Fatalf("%q: %v", sc, err)
		}
		got, _ := f.reg.Get(d.Name)
		if got.BLE != "" || got.Approved || got.Scope == devices.Admin || len(*f.audit) != 0 {
			t.Fatalf("%q: stored %+v, audit %+v", sc, got, *f.audit)
		}
	}
}

func TestCanAddBluetooth(t *testing.T) {
	f := newFixture(t, false)
	if _, err := f.svc.CanAddBluetooth(periphA, boardA); err != nil {
		t.Fatalf("a new board: %v", err)
	}
	d, _ := f.reg.Board(boardA, "round", "0.4.0")
	if _, err := f.svc.AddBluetooth(d, periphA, devices.Act, "x"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.CanAddBluetooth(periphA, boardA); err == nil || got.Name != d.Name || err.Error() != d.Name+" is already one of your boards over Bluetooth" {
		t.Errorf("added already: %+v %v", got, err)
	}
	if _, err := f.svc.CanAddBluetooth(periphB, boardA); err != nil {
		t.Errorf("another identifier: %v", err)
	}
	if err := f.reg.Revoke(d.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CanAddBluetooth(periphB, boardA); err == nil || !strings.Contains(err.Error(), "was revoked: agentctl devices approve") {
		t.Errorf("revoked: %v", err)
	}
}

func TestBluetoothScope(t *testing.T) {
	for sc, ok := range map[devices.Scope]bool{devices.View: true, devices.Act: true, devices.Admin: false, "": false} {
		if err := BluetoothScope(sc); (err == nil) != ok {
			t.Errorf("%q: %v", sc, err)
		}
	}
}
