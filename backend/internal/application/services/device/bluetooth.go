package device

import (
	"context"
	"errors"
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothforget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothscan"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Boards over Bluetooth (docs/protocol.md, "Boards over Bluetooth").
// Scanning, adding a board and forgetting one are commands that work on
// this computer only: each needs admin and is refused from the network. A
// board seen nearby is never added on sight: adding it is the command, and
// the computer pairs with it while the person types the code shown on the
// board's own screen. The Deck Link adapter (link/bluetooth.go) runs that
// pairing and the board's first session; what the board becomes is decided
// here: view or act, never admin, bound to this computer's identifier for
// it, approved, and written to the audit log.

// RegisterBluetooth puts the Bluetooth commands on b.
func RegisterBluetooth(b *bus.Bus, s *Service) {
	bus.Register(b, s.BluetoothScan)
	bus.Register(b, s.BluetoothAdd)
	bus.Register(b, s.BluetoothForget)
}

// radio is Bluetooth on this computer now, or nil without it.
func (s *Service) radio() bluetooth.Radio {
	if s.d.Radio == nil {
		return nil
	}
	return s.d.Radio()
}

// errNoBluetooth: this computer has no Bluetooth (no helper, or demo off).
var errNoBluetooth = apperrors.With(apperrors.ErrUnavailable, bluetooth.NotHere)

// BluetoothScan starts or stops looking for boards. Stopping always works.
func (s *Service) BluetoothScan(_ context.Context, c bluetoothscan.BluetoothScanCommand) (struct{}, error) {
	r := s.radio()
	if r == nil {
		if !c.On {
			return struct{}{}, nil
		}
		return struct{}{}, errNoBluetooth
	}
	if err := r.Scan(c.On); err != nil {
		return struct{}{}, apperrors.With(apperrors.ErrUnavailable, err.Error())
	}
	return struct{}{}, nil
}

// Pairing is a board the add command let through: Run pairs with it.
type Pairing struct {
	ID    string           // this computer's identifier for the board
	Scope access.Scope     // what it gets
	Board bluetooth.Nearby // as the scan saw it
	radio bluetooth.Radio
}

// Run connects, lets the computer pair (the person types the code shown on
// the board) and makes the board one of yours, telling prog each step. It
// takes as long as that takes: a job runs it.
func (p Pairing) Run(ctx context.Context, prog bluetooth.Progress) (devices.Device, error) {
	return p.radio.Add(ctx, p.ID, p.Scope, prog)
}

// BluetoothAdd checks that the board can be added now, with which scope:
// the scope asked for (view or act), else the scope new boards get. The
// pairing itself is the Pairing's Run.
func (s *Service) BluetoothAdd(_ context.Context, c bluetoothadd.BluetoothAddCommand) (Pairing, error) {
	r := s.radio()
	if r == nil || s.d.Devices == nil {
		return Pairing{}, errNoBluetooth
	}
	scope := s.d.Devices.Settings().AutoApprove.Scope
	if c.Scope != "" {
		sc, err := access.ParseScope(c.Scope)
		if err != nil || sc == access.Admin {
			return Pairing{}, apperrors.With(apperrors.ErrInvalid, "a board added over Bluetooth gets view or act; admin is given by hand")
		}
		scope = sc
	}
	if st := r.Status(); !st.Available {
		return Pairing{}, apperrors.With(apperrors.ErrUnavailable, st.Why)
	}
	n, ok := r.Seen(c.ID)
	if !ok {
		return Pairing{}, apperrors.With(apperrors.ErrMissing, "no such board nearby: scan first")
	}
	return Pairing{ID: c.ID, Scope: scope, Board: n, radio: r}, nil
}

// BluetoothForget lets a board go: its link ends and the helper forgets it.
func (s *Service) BluetoothForget(_ context.Context, c bluetoothforget.BluetoothForgetCommand) (struct{}, error) {
	r := s.radio()
	if r == nil {
		return struct{}{}, errNoBluetooth
	}
	r.Forget(c.ID)
	return struct{}{}, nil
}

// BluetoothScope says why a board can't be added over Bluetooth with sc:
// only view and act are given that way.
func BluetoothScope(sc access.Scope) error {
	if sc != access.View && sc != access.Act {
		return errors.New("a board added over Bluetooth gets view or act; admin is given by hand (agentctl devices scope)")
	}
	return nil
}

// CanAddBluetooth says why the board with boardID can't be added on id,
// this computer's Bluetooth identifier for it: it was revoked (approve it
// first), or it is one of your boards there already (that device comes
// back with the error).
func (s *Service) CanAddBluetooth(id, boardID string) (devices.Device, error) {
	if d, ok := s.d.Devices.ByBoardID(boardID); ok && d.Revoked {
		return devices.Device{}, fmt.Errorf("%s was revoked: agentctl devices approve %s first, then add it again", d.Name, d.Name)
	}
	if d, ok := s.d.Devices.ByBLE(id); ok && d.BoardID == boardID && !d.Revoked {
		return d, fmt.Errorf("%s is already one of your boards over Bluetooth", d.Name)
	}
	return devices.Device{}, nil
}

// AddBluetooth makes d one of your boards over Bluetooth: bound to id,
// approved with scope (unless it was approved before), and noted in the
// audit log with how the board proved itself. scope is view or act: admin
// is refused here too, whoever calls, and nothing is bound or written.
func (s *Service) AddBluetooth(d devices.Device, id string, scope access.Scope, how string) (devices.Device, error) {
	if err := BluetoothScope(scope); err != nil {
		return d, err
	}
	if err := s.d.Devices.SetBLE(d.Name, id); err != nil {
		return d, err
	}
	nd, approved, err := s.d.Devices.ApproveAs(d.Name, scope)
	if err != nil {
		return d, err
	}
	if approved {
		s.log(devices.AuditEntry{Device: nd.Name, Action: "approve", Status: 200,
			Detail: "added over Bluetooth with the passkey on its screen, scope " + string(nd.Scope)})
	}
	s.log(devices.AuditEntry{Device: "local", Action: "bluetooth add " + nd.Name, Status: 200,
		Detail: "board id " + d.BoardID + ", confirmed by " + how})
	return nd, nil
}
