package node

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A waiting call whose file doesn't parse is set aside and said, not
// skipped for ever: the other calls still go, the count leaves it out, and
// the next call is kept as usual.
func TestOutboxSetsAsideACallThatDoesntParse(t *testing.T) {
	m := sealedNamed(t, "studio")
	garage := sealedNamed(t, "garage")
	if err := m.put(Machine{Name: "garage", CA: string(garage.CA.PEM), CAFingerprint: garage.CA.Fingerprint()}); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for range 2 {
		c, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/v1/agents/k3f9a2/prompt", []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, c.Key)
	}
	dir := m.outboxDir("garage")
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 2 {
		t.Fatalf("%d files", len(files))
	}
	if err := os.WriteFile(files[0], []byte(`{"key": "half a call`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := m.Waiting("garage")
	if len(got) != 1 || got[0].Key != keys[1] {
		t.Fatalf("waiting: %+v", got)
	}
	if aside, _ := filepath.Glob(files[0] + ".bad-*"); len(aside) != 1 {
		t.Errorf("not set aside: %v", aside)
	}
	if n := m.Pending("garage"); n != 1 {
		t.Errorf("pending %d, want 1", n)
	}
	if _, err := m.Enqueue("garage", "chief@studio", http.MethodPost, "/x", nil); err != nil {
		t.Fatal(err)
	}
	if n := len(m.Waiting("garage")); n != 2 {
		t.Errorf("after one more: %d waiting", n)
	}
}
