package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/bluetooth"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// btRadio is Bluetooth with one board in setup nearby; it keeps its calls.
type btRadio struct{ calls []string }

func (r *btRadio) Status() bluetooth.Status {
	return bluetooth.Status{Available: true, Helper: "running", Radio: "on"}
}
func (r *btRadio) Scan(on bool) error {
	r.calls = append(r.calls, "scan")
	return nil
}
func (r *btRadio) Nearby() []bluetooth.Nearby {
	return []bluetooth.Nearby{{ID: "6B1F2C3D-0000-4000-8000-0000000000C1", Name: "deck-0000c1", BoardID: "AA:BB:CC:00:00:C1", Setup: true}}
}
func (r *btRadio) Seen(id string) (bluetooth.Nearby, bool) {
	for _, n := range r.Nearby() {
		if n.ID == id {
			return n, true
		}
	}
	return bluetooth.Nearby{}, false
}
func (r *btRadio) Add(_ context.Context, id string, scope access.Scope, _ bluetooth.Progress) (devices.Device, error) {
	r.calls = append(r.calls, "add "+id+" "+string(scope))
	return devices.Device{Name: "round-0000c1"}, nil
}
func (r *btRadio) Forget(id string)                         { r.calls = append(r.calls, "forget "+id) }
func (r *btRadio) State(devices.Device) bluetooth.LinkState { return bluetooth.LinkState{} }

// Scan and add are sent as the caller the listener checked: from the
// network they are refused (403, the radio untouched) and each refusal is
// one audit line; from this computer they run. When the listener logs a
// request itself (Audited), the bus leaves the line to it.
func TestBluetoothSentAsTheCaller(t *testing.T) {
	r := newRig(t)
	auditPath := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: auditPath}
	radio := &btRadio{}
	r.a.Bluetooth = radio
	var by access.Caller
	r.a.Caller = func(*http.Request) access.Caller { return by }
	read := func() []devices.AuditEntry {
		b, _ := os.ReadFile(auditPath)
		var out []devices.AuditEntry
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var e devices.AuditEntry
			if l != "" && json.Unmarshal([]byte(l), &e) == nil {
				out = append(out, e)
			}
		}
		return out
	}
	const add = "/admin/v1/bluetooth/boards/6B1F2C3D-0000-4000-8000-0000000000C1/add"
	for _, c := range []struct {
		by     access.Caller
		detail string
	}{
		{access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network), "this works on this computer only"},
		{access.Token("ci", "").Holding(access.Admin, access.Network), "this works on this computer only"},
		{access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local), "refused: act, needs admin"},
		{access.Caller{}, "refused: , needs admin"},
	} {
		by = c.by
		before := len(read())
		if code, out := r.do(t, "POST", "/admin/v1/bluetooth/scan", `{"on":true}`); code != 403 || out["error"] == nil {
			t.Errorf("%s scan: %d %v", by, code, out)
		}
		if code, out := r.do(t, "POST", add, `{"scope":"act"}`); code != 403 || out["id"] != nil {
			t.Errorf("%s add: %d %v", by, code, out)
		}
		es := read()[before:]
		if len(es) != 2 || es[0].Action != "POST /admin/v1/bluetooth/scan" || es[1].Action != "POST "+add ||
			es[0].Status != 403 || es[0].Detail != c.detail || es[1].Detail != c.detail || es[0].Device != by.String() {
			t.Errorf("%s audit: %+v", by, es)
		}
	}
	if len(radio.calls) != 0 {
		t.Fatalf("a refused caller reached the radio: %q", radio.calls)
	}

	// This computer: they run. Without Audited the bus writes the line; with
	// it, the listener does (none here).
	by = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	before := len(read())
	if code, _ := r.do(t, "POST", "/admin/v1/bluetooth/scan", `{"on":true}`); code != 204 {
		t.Fatalf("scan: %d", code)
	}
	if es := read()[before:]; len(es) != 1 || es[0].Status != 200 || es[0].Device != "local" {
		t.Fatalf("scan's line: %+v", es)
	}
	r.a.Audited = func(context.Context) bool { return true }
	before = len(read())
	code, out := r.do(t, "POST", add, `{"scope":"act"}`)
	if code != 202 || out["kind"] != "bluetooth-add" {
		t.Fatalf("add: %d %v", code, out)
	}
	r.waitJob(t, out["id"].(string))
	if es := read()[before:]; len(es) != 0 {
		t.Fatalf("the bus wrote a line the listener writes: %+v", es)
	}
	if strings.Join(radio.calls, ",") != "scan,add 6B1F2C3D-0000-4000-8000-0000000000C1 act" {
		t.Fatalf("radio: %q", radio.calls)
	}
}

// Adding a board that isn't nearby is 404, in the service's words; a scope
// that isn't view or act is 400. Neither reaches the radio.
func TestBluetoothAddAnswers(t *testing.T) {
	r := newRig(t)
	radio := &btRadio{}
	r.a.Bluetooth = radio
	r.a.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	}
	code, out := r.do(t, "POST", "/admin/v1/bluetooth/boards/6B1F2C3D-0000-4000-8000-0000000000FF/add", `{"scope":"act"}`)
	if code != http.StatusNotFound || out["error"] != "no such board nearby: scan first" {
		t.Fatalf("not nearby: %d %v", code, out)
	}
	code, out = r.do(t, "POST", "/admin/v1/bluetooth/boards/6B1F2C3D-0000-4000-8000-0000000000C1/add", `{"scope":"admin"}`)
	if code != http.StatusBadRequest || out["error"] == nil {
		t.Fatalf("admin scope: %d %v", code, out)
	}
	if len(radio.calls) != 0 {
		t.Fatalf("radio: %q", radio.calls)
	}
}

// serve --demo adds a board through the device service too: the scope asked
// for is the one stored, and admin is refused there even when the demo's
// radio is called directly.
func TestDemoBluetoothAddScope(t *testing.T) {
	a := &Admin{Version: "0.1.0", Caller: func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	}}
	if err := UseDemo(a); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(a.DataDir) })
	h := a.Handler()
	do := func(method, path, body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, _ := do("POST", "/admin/v1/bluetooth/scan", `{"on":true}`); code != 204 {
		t.Fatalf("scan: %d", code)
	}
	time.Sleep(2500 * time.Millisecond) // the demo's boards show up one by one
	// Admin, straight to the demo's radio, while the job below runs.
	refused := make(chan error, 1)
	go func() {
		_, err := a.Bluetooth.Add(context.Background(), demoBleOther, access.Admin, func(string, string) {})
		refused <- err
	}()
	code, out := do("POST", "/admin/v1/bluetooth/boards/"+demoBleNew+"/add", `{"scope":"view"}`)
	if code != http.StatusAccepted {
		t.Fatalf("add: %d %v", code, out)
	}
	id, _ := out["id"].(string)
	var j fwsvc.Job
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var ok bool
		if j, ok = a.jobs.get(id); ok && j.State != fwsvc.JobRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s still running", id)
		}
	}
	if j.State != fwsvc.JobDone {
		t.Fatalf("add: %+v", j)
	}
	d, ok := a.Devices.ByBLE(demoBleNew)
	if !ok || !d.Approved || d.Scope != access.View {
		t.Fatalf("stored: %+v %v", d, ok)
	}
	if err := <-refused; err == nil || !strings.Contains(err.Error(), "view or act") {
		t.Fatalf("admin over the demo: %v", err)
	}
	if d, ok := a.Devices.ByBLE(demoBleOther); ok && (d.Approved || d.Scope == access.Admin) {
		t.Fatalf("admin over the demo stored: %+v", d)
	}
}
