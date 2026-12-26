package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
)

// The boards and USB ports pages, one request each (the firmware commands
// are in firmware_local_test.go). {dev} is a board in the registry.
var boardCalls = []struct{ method, path, body string }{
	{"GET", "/admin/v1/ports", ""},
	{"POST", "/admin/v1/ports/cu.usbmodem9001/register", `{"baud":115200}`},
	{"POST", "/admin/v1/ports/cu.usbmodem9001/identify", ""},
	{"POST", "/admin/v1/ports/cu.usbmodem9001/borrow", `{"seconds":60}`},
	{"POST", "/admin/v1/ports/cu.usbmodem9001/return", ""},
	{"POST", "/admin/v1/ports/cu.usbmodem9002/forget", ""},
	{"GET", "/admin/v1/devices", ""},
	{"POST", "/admin/v1/devices/{dev}/approve", ""},
	{"POST", "/admin/v1/devices/{dev}/scope", `{"scope":"view"}`},
	{"POST", "/admin/v1/devices/{dev}/rename", `{"name":"Hall panel"}`},
	{"POST", "/admin/v1/devices/{dev}/wifi", `{"ssid":"Lab","password":"made-up-wifi-secret"}`},
	{"POST", "/admin/v1/devices/{dev}/uplink", `{"uplink":"wifi"}`},
	{"POST", "/admin/v1/devices/{dev}/revoke", ""},
	{"POST", "/admin/v1/devices/{dev}/remove", ""},
	{"GET", "/admin/v1/firmware/builds", ""},
}

// boardsRig is a test service with a board waiting for approval, a
// flasher that counts and a Deck Link that records the Wi-Fi it sends.
func boardsRig(t *testing.T) (*rig, string, *[]string) {
	t.Helper()
	r := newRig(t)
	d, err := r.a.Devices.Board("aa:bb:cc:dd:ee:41", "t4s3-panel", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	sent := &[]string{}
	r.a.SendWifi = func(board, ssid, password string, forget bool) (int, string) {
		*sent = append(*sent, board+" "+ssid)
		return 200, "sent: the board is trying " + ssid
	}
	return r, d.Name, sent
}

func boardPath(path, dev string) string { return strings.ReplaceAll(path, "{dev}", dev) }

// What the pages keep, to show a refused call changed nothing.
func boardsState(t *testing.T, r *rig) string {
	t.Helper()
	cfg, _ := os.ReadFile(r.a.Config)
	names, _ := os.ReadFile(filepath.Join(r.dir, "device-names.json"))
	devs, _ := os.ReadFile(filepath.Join(r.dir, "devices.json"))
	return string(cfg) + "|" + string(names) + "|" + string(devs)
}

// Every route of the two pages is a query or a command on the bus, and
// needs admin on this computer.
func TestBoardsOnTheBus(t *testing.T) {
	r := newRig(t)
	names := map[string]bool{}
	for _, m := range r.a.queries().Messages() {
		names[m.Name()] = true
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s: needs %s on %s", m.Name(), m.Need(), m.Surface())
		}
	}
	for _, n := range []string{"GET /admin/v1/ports", "POST /admin/v1/ports/{id}/{action}", "GET /admin/v1/devices",
		"POST /admin/v1/devices/{id}/{action}", "GET /admin/v1/firmware/builds"} {
		if !names[n] {
			t.Errorf("%s is not on the bus", n)
		}
	}
}

// From a caller on the network, whatever its scope, every one is refused
// before anything is read or changed, and the refusal is audited once,
// under the path it came in on.
func TestBoardsRefusedFromTheNetwork(t *testing.T) {
	r, dev, sent := boardsRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	before := boardsState(t, r)
	for _, scope := range []access.Scope{access.Admin, access.Act} {
		netCaller := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(scope, access.Network)
		r.a.Caller = func(*http.Request) access.Caller { return netCaller }
		from := len(auditLines(t, audit))
		for _, c := range boardCalls {
			code, out := r.do(t, c.method, boardPath(c.path, dev), c.body)
			want := "this works on this computer only"
			if scope == access.Act {
				want = "desk-panel may act, this needs admin"
			}
			if code != http.StatusForbidden || out["error"] != want || len(out) != 1 {
				t.Errorf("%s %s as %s: %d %v", c.method, c.path, scope, code, out)
			}
		}
		lines := auditLines(t, audit)[from:]
		if len(lines) != len(boardCalls) {
			t.Fatalf("%s: %d audit lines for %d refusals: %+v", scope, len(lines), len(boardCalls), lines)
		}
		for i, l := range lines {
			c := boardCalls[i]
			if l.Device != "desk-panel" || l.Status != http.StatusForbidden || l.Detail == "" ||
				l.Action != c.method+" "+boardPath(c.path, dev) || strings.Contains(l.Detail, "made-up-wifi-secret") {
				t.Errorf("line %d: %+v", i, l)
			}
		}
	}
	if after := boardsState(t, r); after != before {
		t.Errorf("a refused call changed what the pages keep:\n%s\n%s", before, after)
	}
	if r.fl.probes != 0 || len(*sent) != 0 || r.a.held(newPort) {
		t.Errorf("a refused call reached a board: %d probes, wifi %v, held %v", r.fl.probes, *sent, r.a.held(newPort))
	}
	// An Admin with no Caller has nobody asking: refused the same way.
	r.a.Caller = nil
	for _, c := range boardCalls {
		if code, _ := r.do(t, c.method, boardPath(c.path, dev), c.body); code != http.StatusForbidden {
			t.Errorf("%s %s without a caller: %d", c.method, c.path, code)
		}
	}
}

// From this computer each one runs as before; the listener writes the line
// of each command (server.Audited), so the bus writes none. Without it,
// the bus writes one per command, in the API's words, and a Wi-Fi password
// is in neither the answers nor the lines.
func TestBoardsAuditedOnce(t *testing.T) {
	r, dev, sent := boardsRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	r.a.Caller = func(*http.Request) access.Caller { return localAdmin }
	r.a.Audited = func(ctx context.Context) bool { return ctx.Value(listenerMark{}) != nil }
	h := r.h
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			req = req.WithContext(context.WithValue(req.Context(), listenerMark{}, true))
		}
		h.ServeHTTP(w, req)
	})
	want := map[string]int{"/ports": 200, "/register": 200, "/identify": 200, "/borrow": 204, "/return": 204, "/forget": 204,
		"/devices": 200, "/approve": 204, "/scope": 204, "/rename": 204, "/wifi": 200, "/uplink": 204, "/revoke": 204,
		"/remove": 204, "/builds": 200}
	for _, c := range boardCalls {
		code, out := r.do(t, c.method, boardPath(c.path, dev), c.body)
		if w := want[c.path[strings.LastIndex(c.path, "/"):]]; code != w {
			t.Errorf("%s %s: %d %v, want %d", c.method, c.path, code, out, w)
		}
		if strings.Contains(fmt.Sprint(out), "made-up-wifi-secret") {
			t.Errorf("%s %s: the password is in the answer", c.method, c.path)
		}
	}
	r.h = h
	if l := auditLines(t, audit); len(l) != 0 {
		t.Fatalf("the bus wrote a line the listener writes: %+v", l)
	}
	if len(*sent) != 1 || (*sent)[0] != dev+" Lab" {
		t.Errorf("wifi sent: %v", *sent)
	}
	r.a.Audited = nil
	code, out := r.do(t, "POST", "/admin/v1/devices/"+dev+"/wifi", `{"ssid":"Lab","password":"made-up-wifi-secret"}`)
	if code != 404 || out["error"] != "no device called "+dev {
		t.Errorf("wifi for a removed board: %d %v", code, out)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/return", ""); code != 204 {
		t.Errorf("return: %d", code)
	}
	if code, _ := r.do(t, "GET", "/admin/v1/ports", ""); code != 200 {
		t.Errorf("ports: %d", code)
	}
	l := auditLines(t, audit)
	if len(l) != 2 || l[0].Action != "POST /admin/v1/devices/"+dev+"/wifi" || l[0].Status != 404 || l[0].Detail != "no device called "+dev ||
		l[1].Action != "POST /admin/v1/ports/cu.usbmodem9001/return" || l[1].Status != 200 || l[1].Device != "local" {
		t.Fatalf("lines: %+v", l)
	}
	b, _ := os.ReadFile(audit)
	if strings.Contains(string(b), "made-up-wifi-secret") {
		t.Errorf("the password is in the audit log:\n%s", b)
	}
}

// A registered port and a device's name are kept in their files whole,
// readable by this user only, with every other key kept and nothing left
// beside them.
func TestBoardsFilesWrittenWhole(t *testing.T) {
	r, dev, _ := boardsRig(t)
	os.WriteFile(r.a.Config, []byte(`{"made-up":{"kept":true}}`), 0o600)
	names := filepath.Join(r.dir, "device-names.json")
	os.WriteFile(names, []byte("{}\n"), 0o600)
	// A second name for each file: a file written whole (a new file renamed
	// over the old one) leaves it as it was; one written in place changes it.
	for _, f := range []string{r.a.Config, names} {
		if err := os.Link(f, filepath.Join(r.dir, "before-"+filepath.Base(f))); err != nil {
			t.Fatal(err)
		}
	}
	if code, out := r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/register", `{"baud":9600}`); code != 200 || out["state"] != boarddesk.PortRegistered {
		t.Fatalf("register: %d %v", code, out)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/devices/"+dev+"/rename", `{"name":"Hall panel"}`); code != 204 {
		t.Fatalf("rename: %d", code)
	}
	b, _ := os.ReadFile(r.a.Config)
	if want := "{\n  \"link\": {\n    \"ports\": [\n      {\n        \"baud\": 9600,\n        \"path\": \"/dev/cu.usbmodem9001\"\n      }\n    ]\n  },\n  \"made-up\": {\n    \"kept\": true\n  }\n}\n"; string(b) != want {
		t.Errorf("config.json:\n%s", b)
	}
	b, _ = os.ReadFile(filepath.Join(r.dir, "device-names.json"))
	if !strings.Contains(string(b), `"`+dev+`": "Hall panel"`) {
		t.Errorf("device-names.json:\n%s", b)
	}
	for _, name := range []string{"config.json", "device-names.json"} {
		fi, err := os.Stat(filepath.Join(r.dir, name))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, fi.Mode(), err)
		}
	}
	for f, was := range map[string]string{"config.json": `{"made-up":{"kept":true}}`, "device-names.json": "{}\n"} {
		if b, _ := os.ReadFile(filepath.Join(r.dir, "before-"+f)); string(b) != was {
			t.Errorf("%s was written in place, not whole:\n%s", f, b)
		}
	}
	ents, _ := os.ReadDir(r.dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") || strings.Contains(e.Name(), ".tmp") || strings.HasSuffix(e.Name(), "~") {
			t.Errorf("left beside the files: %s", e.Name())
		}
	}
}

// Each route answers as before: a change with nothing to say is a 204 with
// no body and no content type; a list or a row is JSON.
func TestBoardsAnswerShapes(t *testing.T) {
	r, dev, _ := boardsRig(t)
	want := map[string]int{
		"/admin/v1/ports": 200, "/admin/v1/ports/cu.usbmodem9001/register": 200,
		"/admin/v1/ports/cu.usbmodem9001/identify": 200, "/admin/v1/ports/cu.usbmodem9001/borrow": 204,
		"/admin/v1/ports/cu.usbmodem9001/return": 204, "/admin/v1/ports/cu.usbmodem9002/forget": 204,
		"/admin/v1/devices": 200, "/admin/v1/devices/{dev}/approve": 204, "/admin/v1/devices/{dev}/scope": 204,
		"/admin/v1/devices/{dev}/rename": 204, "/admin/v1/devices/{dev}/wifi": 200, "/admin/v1/devices/{dev}/uplink": 204,
		"/admin/v1/devices/{dev}/revoke": 204, "/admin/v1/devices/{dev}/remove": 204, "/admin/v1/firmware/builds": 200,
	}
	for _, c := range boardCalls {
		req := httptest.NewRequest(c.method, boardPath(c.path, dev), strings.NewReader(c.body))
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, req)
		r.a.Wait()
		code, ct, body := w.Code, w.Header().Get("Content-Type"), w.Body.String()
		switch {
		case code != want[c.path]:
			t.Errorf("%s %s: %d, want %d: %s", c.method, c.path, code, want[c.path], body)
		case code == 204 && (body != "" || ct != ""):
			t.Errorf("%s %s: 204 with %q %q", c.method, c.path, ct, body)
		case code == 200 && (ct != "application/json" || !strings.HasPrefix(body, "{")):
			t.Errorf("%s %s: 200 with %q %q", c.method, c.path, ct, body)
		}
	}
}

// A body is read up to 1 KB: past that it is cut, so a longer one doesn't
// count. A rename is refused and changes nothing; a register keeps its
// default speed.
func TestBoardsBodyLimit(t *testing.T) {
	r, dev, _ := boardsRig(t)
	body := func(json string, size int) string {
		return json[:len(json)-1] + strings.Repeat(" ", size-len(json)) + "}"
	}
	before := boardsState(t, r)
	if code, _ := r.do(t, "POST", "/admin/v1/devices/"+dev+"/rename", body(`{"name":"Desk"}`, 1025)); code != 400 || boardsState(t, r) != before {
		t.Errorf("a rename over 1 KB: %d, changed %v", code, boardsState(t, r) != before)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/devices/"+dev+"/rename", body(`{"name":"Desk"}`, 1024)); code != 204 || r.a.Labels()[dev] != "Desk" {
		t.Errorf("a rename of 1 KB: %d, names %v", code, r.a.Labels())
	}
	if code, _ := r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/register", body(`{"baud":9600}`, 1025)); code != 200 {
		t.Fatalf("register: %d", code)
	}
	if ps := r.a.registeredPorts(); len(ps) != 1 || ps[0].Baud != 115200 {
		t.Errorf("a register over 1 KB: %+v", ps)
	}
}

// The boards page's "ota" says whether this copy can send firmware over
// Wi-Fi: it follows the OTA sender, not the store of local images.
func TestBoardsPageOTAFlag(t *testing.T) {
	r, _, _ := boardsRig(t)
	r.a.Local = &fakeLocal{}
	if _, out := r.do(t, "GET", "/admin/v1/devices", ""); out["ota"] != false {
		t.Errorf("no OTA sender: ota %v", out["ota"])
	}
	r.a.OTA = &fakeOTA{a: r.a, end: boardlink.FirmwareDone}
	if _, out := r.do(t, "GET", "/admin/v1/devices", ""); out["ota"] != true {
		t.Errorf("with an OTA sender: ota %v", out["ota"])
	}
}
