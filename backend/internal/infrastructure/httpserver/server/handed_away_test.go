package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// handed-away.json keeps a session handed over for awayFor: an older one
// is forgotten (it comes back as a new conversation, not over the copy).
func TestHandedAwayForgetsOldOnes(t *testing.T) {
	a := &awayFile{path: filepath.Join(t.TempDir(), "handed-away.json")}
	b, _ := json.Marshal(map[string]time.Time{
		awayKey("s-old", "attic"):   time.Now().Add(-awayFor - time.Hour),
		awayKey("s-young", "attic"): time.Now().Add(-awayFor + time.Hour),
	})
	if err := os.WriteFile(a.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if a.Was("s-old", "attic") {
		t.Error("a session handed over more than awayFor ago is remembered")
	}
	if !a.Was("s-young", "attic") || a.Was("s-young", "cellar") {
		t.Error("a session handed over within awayFor is forgotten, or remembered for another machine")
	}
	a.Mark("s-new", "cellar")
	var m map[string]time.Time
	b, _ = os.ReadFile(a.path)
	if err := json.Unmarshal(b, &m); err != nil || len(m) != 2 {
		t.Fatalf("kept %v %v, want the young one and the new one", m, err)
	}
	a.Clear("s-young")
	if a.Was("s-young", "attic") || !a.Was("s-new", "cellar") {
		t.Error("Clear took the wrong one")
	}
}

// At most awayMax sessions are kept: one more pushes the oldest out.
func TestHandedAwayCap(t *testing.T) {
	a := &awayFile{path: filepath.Join(t.TempDir(), "handed-away.json")}
	m := map[string]time.Time{}
	start := time.Now().Add(-24 * time.Hour)
	for i := range awayMax {
		m[awayKey(fmt.Sprintf("s%03d", i), "attic")] = start.Add(time.Duration(i) * time.Minute)
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(a.path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	a.Mark("s-new", "attic")
	b, _ = os.ReadFile(a.path)
	m = nil
	if err := json.Unmarshal(b, &m); err != nil || len(m) != awayMax {
		t.Fatalf("%d kept, want %d: %v", len(m), awayMax, err)
	}
	if a.Was("s000", "attic") || !a.Was("s001", "attic") || !a.Was("s-new", "attic") {
		t.Error("not the oldest pushed out")
	}
}
