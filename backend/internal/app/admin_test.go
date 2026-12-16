package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// The management API the service builds asks its queries as the caller its
// listener checked, and audits refusals in the deck's audit log: through
// the unix socket the diagnostics answer; without a listener they are
// refused.
func TestAdminAsksAsTheListenersCaller(t *testing.T) {
	w := wireDeck(t, true)
	if w.admin.Admin.Caller == nil || w.admin.Admin.Audit != w.web.Server.Audit {
		t.Fatalf("caller set: %v, audit is the server's: %v", w.admin.Admin.Caller != nil, w.admin.Admin.Audit == w.web.Server.Audit)
	}
	w.web.Server.Admin = w.admin.Admin.Handler()
	rec := httptest.NewRecorder()
	w.web.Handlers.UnixHandler(nil).ServeHTTP(rec, httptest.NewRequest("GET", "/admin/v1/diagnostics", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("on the unix socket: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	w.admin.Admin.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/admin/v1/diagnostics", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("without a listener: %d", rec.Code)
	}
}

// Bluetooth's scan and add are commands that work on this computer only:
// through the unix socket they run, from a caller off this computer they
// are refused, and each request is one line in the audit log (the
// listener's: the bus leaves a command's line to it).
func TestBluetoothCommandsAuditedOnce(t *testing.T) {
	w := wireDeck(t, true)
	if w.admin.Admin.Audited == nil {
		t.Fatal("the management API doesn't know which requests its listener logs")
	}
	lines := func(action string) (n int, status []int) {
		b, _ := os.ReadFile(w.web.Server.Audit.Path)
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var e devices.AuditEntry
			if json.Unmarshal([]byte(l), &e) == nil && e.Action == action {
				n++
				status = append(status, e.Status)
			}
		}
		return n, status
	}
	const scan, add = "/admin/v1/bluetooth/scan", "/admin/v1/bluetooth/boards/6B1F2C3D-0000-4000-8000-00000000D001/add"
	w.web.Server.Admin = w.admin.Admin.Handler()
	post := func(path string) int {
		rec := httptest.NewRecorder()
		w.web.Handlers.UnixHandler(nil).ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(`{"on":false}`)))
		return rec.Code
	}
	if code := post(scan); code != http.StatusNoContent {
		t.Fatalf("scan on the unix socket: %d", code)
	}
	if n, st := lines("POST " + scan); n != 1 || st[0] != http.StatusNoContent {
		t.Fatalf("scan: %d lines %v", n, st)
	}
	// A caller from the network, as if a listener had let one through.
	w.admin.Admin.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network)
	}
	for _, path := range []string{scan, add} {
		if code := post(path); code != http.StatusForbidden {
			t.Errorf("%s from the network: %d", path, code)
		}
	}
	if n, st := lines("POST " + scan); n != 2 || st[1] != http.StatusForbidden {
		t.Errorf("refused scan: %d lines %v", n, st)
	}
	if n, st := lines("POST " + add); n != 1 || st[0] != http.StatusForbidden {
		t.Errorf("refused add: %d lines %v", n, st)
	}
}
