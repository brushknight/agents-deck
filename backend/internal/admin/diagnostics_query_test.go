package admin

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// The diagnostics are asked as the caller the listener checked. From the
// network they are refused, whatever the scope, and the refusal is audited
// once, with a long name cut; from this computer they are answered with no
// audit line.
func TestDiagnosticsAskedAsTheCaller(t *testing.T) {
	r := newRig(t)
	auditPath := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: auditPath}
	os.WriteFile(r.a.LogFile, []byte("2026/11/10 10:42:15 web: GET /admin/v1/system 200\n"), 0o600)
	long := strings.Repeat("p", 2000)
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

	for i, c := range []struct {
		by     access.Caller
		code   int
		detail string
	}{
		{access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network), 403, "this works on this computer only"},
		{access.Caller{Kind: access.KindDevice, Name: long}.Holding(access.View, access.Network), 403, "refused: view, needs admin"},
		{access.Caller{}, 403, "refused: , needs admin"}, // no listener checked it
		{access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local), 200, ""},
		{access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local), 200, ""},
	} {
		by = c.by
		code, out := r.do(t, "GET", "/admin/v1/diagnostics", "")
		if code != c.code {
			t.Errorf("%s: %d %v", by, code, out)
		}
		lines := read()
		if c.code == 200 {
			if _, ok := out["report"].(string); !ok || len(lines) != min(i, 3) {
				t.Errorf("%s: %v, %d audit lines", by, out, len(lines))
			}
			continue
		}
		if out["report"] != nil || len(lines) != i+1 {
			t.Fatalf("%s: %v, %d audit lines", by, out, len(lines))
		}
		e := lines[i]
		if e.Action != "GET /admin/v1/diagnostics" || e.Status != 403 || e.Detail != c.detail || len(e.Device) > devices.MaxAuditField+32 {
			t.Errorf("%s: audit %+v", by, e)
		}
	}
}

// Without a caller (an Admin mounted with no listener to say who asks),
// the diagnostics are refused and the refusal is audited once.
func TestDiagnosticsWithoutACaller(t *testing.T) {
	r := newRig(t)
	auditPath := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: auditPath}
	r.a.Caller = nil
	if code, out := r.do(t, "GET", "/admin/v1/diagnostics", ""); code != 403 || out["report"] != nil {
		t.Fatalf("%d %v", code, out)
	}
	b, _ := os.ReadFile(auditPath)
	if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); len(lines) != 1 || !strings.Contains(lines[0], `"status":403`) {
		t.Errorf("audit: %q", b)
	}
}
