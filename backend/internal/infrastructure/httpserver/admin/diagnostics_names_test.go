package admin

import (
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// An agent's working folder is one of the names left out, even where no
// other rule would catch it (one segment is not a path).
func TestDiagnosticsLeaveOutTheFolder(t *testing.T) {
	r := newRig(t)
	r.a.Store.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "t-one", Tool: "claude", Status: model.Idle,
		Cwd: "/zephyrwork", Folder: "f-two"}})
	os.WriteFile(r.a.LogFile, []byte("2026/11/10 10:42:07 started in /zephyrwork today\n"), 0o600)
	_, out := r.do(t, "GET", "/admin/v1/diagnostics", "")
	if report, _ := out["report"].(string); strings.Contains(report, "zephyrwork") || !strings.Contains(report, "started in <name> today") {
		t.Errorf("%s", report)
	}
}
