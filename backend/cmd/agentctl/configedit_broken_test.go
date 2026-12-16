//go:build !windows

package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// A running service started on a good config.json, which then broke: the
// CLI reads it as broken and sends no edit, so the service can't write
// over it. With a good file the same edit goes to the service.
func TestBrokenConfigNoEditSent(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	t.Setenv("AGENTSTERM_SOCK", "")
	l, err := net.Listen("unix", paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		w.Write([]byte(`{"Message": "term = tmux"}`))
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	edit := httpserver.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}
	for name, body := range map[string]string{"null": "null", "a wrong type": `{"deviceAddr": 7341}`, "cut short": `{"term": "iterm",`} {
		if err := os.WriteFile(filepath.Join(paths.Data(), "config.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := editConfig(edit); err == nil {
			t.Errorf("%s: no error", name)
		}
		if n := sent.Load(); n != 0 {
			t.Fatalf("%s: %d edits sent to the service", name, n)
		}
	}
	os.WriteFile(filepath.Join(paths.Data(), "config.json"), []byte(`{"term": "iterm"}`), 0o600)
	if _, err := editConfig(edit); err != nil || sent.Load() != 1 {
		t.Errorf("a good file: %v, %d sent", err, sent.Load())
	}
}

// The service side: started on a good file (startConfig), the file then
// breaks. Its own edit (POST /local/config, through applyConfigEdit) is
// refused, and the file is kept as it is.
func TestServiceKeepsAFileBrokenLater(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	path := filepath.Join(paths.Data(), "config.json")
	os.WriteFile(path, []byte(`{"term": "iterm"}`), 0o600)
	if cfg := startConfig(); cfg.Broken != nil {
		t.Fatal(cfg.Broken)
	}
	for name, body := range map[string]string{"null": "null", "a wrong type": `{"deviceAddr": 7341, "term": "iterm"}`} {
		os.WriteFile(path, []byte(body), 0o600)
		if _, err := applyConfigEdit(httpserver.ConfigEdit{Op: "set", Key: "term", Value: "tmux"}); err == nil {
			t.Errorf("%s: edited", name)
		}
		if b, _ := os.ReadFile(path); string(b) != body {
			t.Errorf("%s: the file is now %s", name, b)
		}
	}
}
