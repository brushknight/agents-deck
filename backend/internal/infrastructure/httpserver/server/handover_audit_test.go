package server

// Only a part of the archive or an ask again that ran as asked goes
// without audit lines; refusals and anything that starts an export have
// theirs, whatever the body's bytes look like.

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func handoverCallFromStudio(t *testing.T, s *Server, key, rest, body string) (int, string) {
	t.Helper()
	studio := devices.Device{Name: "studio", Scope: access.Admin}
	code, out := s.runFromMachine(studio, machines.Call{Key: key, By: "local@studio", Scope: "admin", Method: "POST",
		Path: "/v1/agents/k3f9a2/" + rest, Body: []byte(body)})
	return code, string(out)
}

// handoverAudit is the lines of s's audit log naming key or path, the ones
// written since n lines.
func handoverAudit(t *testing.T, s *Server, n int, has string) (lines []string, all int) {
	t.Helper()
	raw, _ := os.ReadFile(s.Audit.Path)
	every := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for _, l := range every[min(n, len(every)):] {
		if strings.Contains(l, has) {
			lines = append(lines, l)
		}
	}
	return lines, len(every)
}

// Scenario: a machine reads an export that isn't there (not its own, or
// expired): refused, and both lines are written.
func TestRefusedHandoverReadIsAudited(t *testing.T) {
	_, b, _, _, _ := handoverPair(t)
	_, n := handoverAudit(t, b.s, 0, "")
	code, out := handoverCallFromStudio(t, b.s, "r1", "handover/read", `{"archive":true,"offset":0}`)
	if code != http.StatusConflict {
		t.Fatalf("%d %s", code, out)
	}
	lines, _ := handoverAudit(t, b.s, n, "/v1/agents/k3f9a2/handover/read")
	if len(lines) != 2 || !strings.Contains(lines[0], "asked by local@studio, key r1") || !strings.Contains(lines[1], `"status":409`) {
		t.Errorf("lines: %v", lines)
	}
}

// Scenario: "again" given twice, the last false, which encoding/json
// would take as a first ask and start an export unlogged: the body is
// refused, logged, and nothing stops. A first ask is always logged.
func TestDuplicateKeyExportIsRefusedAndAudited(t *testing.T) {
	_, b, _, cb, _ := handoverPair(t)
	_, n := handoverAudit(t, b.s, 0, "")
	code, out := handoverCallFromStudio(t, b.s, "e1", "handover/export", `{"archive":true,"again":true,"again":false}`)
	if code != http.StatusBadRequest {
		t.Fatalf("%d %s", code, out)
	}
	if stopped, _, _ := cb.seenMoves(); len(stopped) != 0 {
		t.Fatalf("attic stopped the agent: %v", stopped)
	}
	lines, n := handoverAudit(t, b.s, n, "/v1/agents/k3f9a2/handover/export")
	if len(lines) != 2 || !strings.Contains(lines[1], `"status":400`) {
		t.Errorf("lines: %v", lines)
	}
	// A first ask that starts the export has its lines.
	if code, out := handoverCallFromStudio(t, b.s, "e2", "handover/export", `{"archive":true,"again":false}`); code != http.StatusOK {
		t.Fatalf("%d %s", code, out)
	}
	if stopped, _, _ := cb.seenMoves(); len(stopped) != 1 {
		t.Fatalf("stopped %v", stopped)
	}
	if lines, _ := handoverAudit(t, b.s, n, "/v1/agents/k3f9a2/handover/export"); len(lines) != 2 {
		t.Errorf("start lines: %v", lines)
	}
}

func TestOnceEach(t *testing.T) {
	for body, want := range map[string]bool{
		`{}`: true, `{"a":1,"b":{"a":2}}`: true, `{"a":1,"a":1}`: false, `{"again":true,"again":false}`: false,
		`[]`: false, `{"a":1`: false, `"x"`: false,
	} {
		if onceEach([]byte(body)) != want {
			t.Errorf("%s: %v", body, !want)
		}
	}
}
