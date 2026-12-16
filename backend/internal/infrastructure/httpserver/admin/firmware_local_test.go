package admin

import (
	"bufio"
	"bytes"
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
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// firmwareCalls are the management API's firmware commands, one request
// each, the way the page or agentctl sends them.
func firmwareCalls(dev, job string) []struct{ method, path, ctype, body string } {
	return []struct{ method, path, ctype, body string }{
		{"POST", "/admin/v1/ports/cu.usbmodem9001/flash", "", `{"board":"t4s3"}`},
		{"POST", "/admin/v1/devices/" + dev + "/update", "", `{}`},
		{"POST", "/admin/v1/devices/" + dev + "/firmware-file", "application/octet-stream", string(espApp(9, "0.2.0"))},
		{"POST", "/admin/v1/devices/" + dev + "/install-file", "", `{"file":"0123456789abcdef"}`},
		{"POST", "/admin/v1/ports/cu.usbmodem9001/firmware-file", "application/octet-stream", string(espApp(9, "0.2.0"))},
		{"POST", "/admin/v1/ports/cu.usbmodem9001/install-file", "", `{"file":"0123456789abcdef"}`},
		{"POST", "/admin/v1/firmware/builds", "multipart/form-data; boundary=x", "--x--\r\n"},
		{"DELETE", "/admin/v1/firmware/builds/t4s3/all", "", ""},
		{"POST", "/admin/v1/jobs/" + job + "/cancel", "", ""},
	}
}

func auditLines(t *testing.T, path string) []devices.AuditEntry {
	t.Helper()
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []devices.AuditEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e devices.AuditEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// Firmware works on this computer only: every firmware command from a
// caller on the network is refused before anything is looked up or read,
// whatever its scope, and the refusal is audited once. Nothing reaches a
// board, a port or the files.
func TestFirmwareCommandsRefusedFromTheNetwork(t *testing.T) {
	r, ota, loc, dev := fileRig(t)
	r.links = []boardlink.LinkInfo{{Board: dev, Transport: boardlink.OverSerial, Where: usbPort, Approved: true}}
	r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/register", "")
	r.addBuild(t, makeBuild("t4s3", "0.3.0-dev.7", true))
	// A job that runs, for the cancel.
	r.fl.block = true
	code, job := r.do(t, "POST", "/admin/v1/ports/cu.usbmodem9001/flash", `{"board":"t4s3"}`)
	if code != 202 {
		t.Fatalf("local flash: %d %v", code, job)
	}
	id := job["id"].(string)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if j, _ := r.a.jobs.get(id); j.Stage == "write" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the local flash never wrote")
		}
	}
	defer func() {
		r.a.jobs.book().Cancel(id)
		r.waitJob(t, id)
	}()
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	r.fl.mu.Lock()
	writes := r.fl.writes
	r.fl.mu.Unlock()
	files := entries(t, filepath.Join(r.dir, "firmware-files"))
	for _, scope := range []access.Scope{access.Admin, access.View} {
		netCaller := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(scope, access.Network)
		r.a.Caller = func(*http.Request) access.Caller { return netCaller }
		before := len(auditLines(t, audit))
		calls := firmwareCalls(dev, id)
		for _, c := range calls {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			if c.ctype != "" {
				req.Header.Set("Content-Type", c.ctype)
			}
			w := httptest.NewRecorder()
			r.h.ServeHTTP(w, req)
			var out map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &out)
			want := "this works on this computer only"
			if scope == access.View {
				want = "desk-panel may view, this needs admin"
			}
			if w.Code != http.StatusForbidden || out["error"] != want {
				t.Errorf("%s %s as %s: %d %v", c.method, c.path, scope, w.Code, out)
			}
		}
		lines := auditLines(t, audit)[before:]
		if len(lines) != len(calls) {
			t.Fatalf("%s: %d audit lines for %d refusals: %+v", scope, len(lines), len(calls), lines)
		}
		for i, l := range lines {
			if l.Device != "desk-panel" || l.Status != http.StatusForbidden || l.Action != calls[i].method+" "+calls[i].path || l.Detail == "" {
				t.Errorf("line %d: %+v", i, l)
			}
		}
	}
	if j, _ := r.a.jobs.get(id); j.State != fwsvc.JobRunning {
		t.Errorf("the running job was stopped from the network: %+v", j)
	}
	r.fl.mu.Lock()
	wrote := r.fl.writes
	r.fl.mu.Unlock()
	if n := len(r.a.jobs.book().List()); n != 1 || wrote != writes || len(ota.offered) != 0 || len(loc.added) != 0 {
		t.Errorf("a refused command ran: %d jobs, %d writes, %v %v", n, wrote, ota.offered, loc.added)
	}
	if got := entries(t, filepath.Join(r.dir, "firmware-files")); got != files {
		t.Errorf("a refused file was kept: %d files, had %d", got, files)
	}
	// The list is a query on the bus too since M04b: asked from this computer.
	r.a.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	}
	if _, out := r.do(t, "GET", "/admin/v1/firmware/builds", ""); len(out["builds"].([]any)) != 1 {
		t.Errorf("builds: %v", out)
	}
}

func entries(t *testing.T, dir string) int {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	return len(ents)
}

// The listener writes the line of every command (server.Audited), so the
// bus writes none: one line each, refused or not. Without that listener,
// the bus writes the line.
func TestFirmwareCommandsAuditedOnce(t *testing.T) {
	r := newRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	r.a.Audited = func(context.Context) bool { return true }
	r.a.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network)
	}
	if code, _ := r.do(t, "POST", "/admin/v1/jobs/nope/cancel", ""); code != 403 {
		t.Fatalf("refused: %d", code)
	}
	r.a.Caller = func(*http.Request) access.Caller { return localAdmin }
	if code, _ := r.do(t, "POST", "/admin/v1/jobs/nope/cancel", ""); code != 409 {
		t.Fatalf("not running: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 0 {
		t.Fatalf("the bus wrote a line the listener writes: %+v", l)
	}
	r.a.Audited = nil
	if code, out := r.do(t, "POST", "/admin/v1/jobs/nope/cancel", ""); code != 409 || out["error"] != "that job isn't running" {
		t.Fatalf("not running: %d %v", code, out)
	}
	if l := auditLines(t, audit); len(l) != 1 || l[0].Device != "local" || l[0].Status != 409 || l[0].Detail != "that job isn't running" ||
		l[0].Action != "POST /admin/v1/jobs/nope/cancel" {
		t.Fatalf("lines: %+v", l)
	}
	// A query's refusal is the bus's to write, listener or not.
	r.a.Audited = func(context.Context) bool { return false }
	r.a.Caller = func(*http.Request) access.Caller { return access.Caller{} }
	if code, _ := r.do(t, "GET", "/admin/v1/diagnostics", ""); code != 403 {
		t.Fatalf("diagnostics: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 2 || l[1].Status != 403 {
		t.Fatalf("lines: %+v", l)
	}
}

var localAdmin = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)

// An upload refused from the network is never read: the body stays unread.
func TestFirmwareFileUnreadWhenRefused(t *testing.T) {
	r, _, _, dev := fileRig(t)
	r.a.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network)
	}
	body := &countReader{r: bytes.NewReader(espApp(9, "0.2.0"))}
	req := httptest.NewRequest("POST", "/admin/v1/devices/"+dev+"/firmware-file", body)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	if w.Code != 403 || body.n != 0 {
		t.Fatalf("%d, read %d bytes", w.Code, body.n)
	}
}

type countReader struct {
	r *bytes.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}
