package node

import (
	"net/http"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
)

// A read of a handover's archive runs, live or from the outbox, but
// neither its key nor its answer (the archive itself) is kept on disk.
func TestArchiveReadsAreKeptNowhere(t *testing.T) {
	m, ran := receiver(t)
	part := `{"data":"` + strings.Repeat("A", 1<<20) + `"}`
	m.Exec = func(_ devices.Device, c machines.Call) (int, []byte) {
		*ran = append(*ran, c.Key)
		return http.StatusOK, []byte(part)
	}
	read := machines.Call{Key: "r1", By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/agents/k3f9a2/handover/read",
		Body: []byte(`{"archive":true,"offset":0}`)}
	if w := act(m, read); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"code":200`) || w.Body.Len() < 1<<20 {
		t.Fatalf("act: %d, %d bytes", w.Code, w.Body.Len())
	}
	// The same key again runs again (it changes nothing).
	read.Key = "r1"
	if code, answers := outbox(m, read); code != http.StatusOK || len(answers) != 1 || answers[0].Code != http.StatusOK {
		t.Fatalf("outbox: %d %+v", code, len(answers))
	}
	if len(*ran) != 2 {
		t.Fatalf("ran %v", *ran)
	}
	if seen, _ := m.loadSeen("studio"); len(seen) != 0 {
		t.Errorf("kept: %d keys", len(seen))
	}
	// Any other call is still kept.
	if w := act(m, call("k1")); w.Code != http.StatusOK {
		t.Fatalf("act: %d", w.Code)
	}
	if seen, _ := m.loadSeen("studio"); len(seen) != 1 {
		t.Errorf("kept: %d keys", len(seen))
	}
}
