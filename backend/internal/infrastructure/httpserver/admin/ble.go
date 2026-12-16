package admin

import (
	"context"
	"errors"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/bluetoothscan"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	device "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
)

// Bluetooth in the management API: whether this computer can use it, scanning
// for boards nearby, adding one (the computer pairs with it while the person
// types the code shown on the board), and each board's uplink preference.
// Scanning and adding are the device service's commands (services/device,
// bluetooth.go), sent on this API's bus as the caller the listener checked:
// they work on this computer only.

// BluetoothBoard is a board seen in the scan.
type BluetoothBoard struct {
	ID       string `json:"id"`   // this computer's identifier for it: the {id} to add
	Name     string `json:"name"` // what it advertises: deck-<last 6 of its board id>
	RSSI     int    `json:"rssi,omitempty"`
	Board    string `json:"board,omitempty"` // the catalog board
	Model    string `json:"model,omitempty"` // that board's name
	BoardID  string `json:"boardId,omitempty"`
	Firmware string `json:"firmware,omitempty"`
	Setup    bool   `json:"setup"`            // ready to be added (not bonded to a computer)
	Device   string `json:"device,omitempty"` // already one of your devices: its id
	Added    bool   `json:"added"`            // and added over Bluetooth on this computer
}

func (a *Admin) btStatus() bluetooth.Status {
	if a.Bluetooth == nil {
		return bluetooth.Status{Helper: "none", Why: bluetooth.NotHere}
	}
	return a.Bluetooth.Status()
}

// radio is Bluetooth for the device service: nil when this computer has
// none.
func (a *Admin) radio() bluetooth.Radio {
	if a.Bluetooth == nil {
		return nil
	}
	return a.Bluetooth
}

// writeBluetoothErr answers a Bluetooth command that failed, in the words of
// the error, with the status of its kind.
func writeBluetoothErr(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, apperrors.ErrForbidden), errors.Is(err, apperrors.ErrLocalOnly):
		code = http.StatusForbidden
	case errors.Is(err, apperrors.ErrInvalid):
		code = http.StatusBadRequest
	case errors.Is(err, apperrors.ErrMissing):
		code = http.StatusNotFound
	case errors.Is(err, apperrors.ErrUnavailable):
		code = http.StatusServiceUnavailable
	}
	writeErr(w, code, err.Error())
}

// bluetoothStatus: GET /admin/v1/bluetooth.
func (a *Admin) bluetoothStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.btStatus())
}

// bluetoothScan: POST /admin/v1/bluetooth/scan {"on": true|false} (on by
// default).
func (a *Admin) bluetoothScan(w http.ResponseWriter, r *http.Request) {
	b := struct {
		On *bool `json:"on"`
	}{}
	if err := readBody(r, 1024, &b); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	on := b.On == nil || *b.On
	if _, err := bus.Send[bluetoothscan.BluetoothScanCommand, struct{}](r.Context(), a.queries(),
		bluetoothscan.BluetoothScanCommand{On: on, Caller: a.caller(r)}); err != nil {
		writeBluetoothErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bluetoothBoards: GET /admin/v1/bluetooth/boards, the boards seen since the
// scan started.
func (a *Admin) bluetoothBoards(w http.ResponseWriter, r *http.Request) {
	st := a.btStatus()
	rows := []BluetoothBoard{}
	if a.Bluetooth != nil {
		cat, _ := a.cachedCatalog()
		for _, n := range a.Bluetooth.Nearby() {
			row := BluetoothBoard{ID: n.ID, Name: n.Name, RSSI: n.RSSI, Board: n.Board, BoardID: n.BoardID, Firmware: n.Firmware, Setup: n.Setup}
			if cat != nil {
				for _, b := range cat.Boards {
					if b.Board == n.Board {
						row.Model = b.Name
					}
				}
			}
			if a.Devices != nil {
				if d, ok := a.Devices.ByBLE(n.ID); ok {
					row.Device, row.Added = d.Name, true
				} else if d, ok := a.Devices.ByBoardID(n.BoardID); ok {
					row.Device = d.Name
				}
			}
			rows = append(rows, row)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"boards": rows, "scanning": st.Scanning, "available": st.Available, "why": st.Why})
}

// bluetoothAdd: POST /admin/v1/bluetooth/boards/{id}/add {"scope": "view" |
// "act"}. A job: connect, passkey (type the code shown on the board into the
// window the computer opens), connected, done; or failed with the reason.
func (a *Admin) bluetoothAdd(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Scope string `json:"scope"`
	}
	if err := readBody(r, 1024, &b); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	p, err := bus.Send[bluetoothadd.BluetoothAddCommand, device.Pairing](r.Context(), a.queries(),
		bluetoothadd.BluetoothAddCommand{ID: id, Scope: b.Scope, Caller: a.caller(r)})
	if err != nil {
		writeBluetoothErr(w, err)
		return
	}
	n := p.Board
	if j, ok := a.jobs.running(func(j fwsvc.Job) bool { return j.Kind == "bluetooth-add" && j.Port == id }); ok {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "that board is being added already", "job": j.ID})
		return
	}
	job := a.jobs.start(fwsvc.Job{Kind: "bluetooth-add", Port: id, Board: n.Board, Stage: "connect",
		Message: "Connecting to " + orWord(n.Name, "the board")},
		func(ctx context.Context, up func(func(*fwsvc.Job))) error {
			steps := map[string]int{"connect": 10, "passkey": 30, "connected": 80, "done": 100}
			d, err := p.Run(ctx, func(stage, msg string) {
				up(func(j *fwsvc.Job) {
					j.Stage, j.Message, j.Percent = stage, msg, steps[stage]
					if stage == "connected" {
						j.Steps = append(j.Steps, "Paired")
					}
				})
			})
			if err != nil {
				up(func(j *fwsvc.Job) { j.Message = "Not added: " + err.Error() })
				return err
			}
			up(func(j *fwsvc.Job) { j.Device = d.Name })
			if a.Store != nil {
				a.Store.Touch()
			}
			return nil
		})
	writeJSON(w, http.StatusAccepted, job)
}

func orWord(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
