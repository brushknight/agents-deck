//go:build !windows

package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/paths"
)

// A demo deck links two agents over the local socket, as the page and
// agentctl do: the link is kept in memory and listed.
func TestDemoDeckLinksAgents(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fleet.json")
	if err := os.WriteFile(file, []byte(testDataset), 0o600); err != nil {
		t.Fatal(err)
	}
	env := demoDeckWith(t, "wait02", "--fixture", file)
	var home string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "AGENTSTERM_HOME="); ok {
			home = v
		}
	}
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(home, "agentd.sock"))
		},
	}}
	do := func(method, path string) (int, string) {
		req, _ := http.NewRequest(method, "http://agentd"+path, nil)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(b))
	}
	if code, body := do("PUT", "/v1/links/work01/wait02"); code != http.StatusNoContent {
		t.Fatalf("linking two agents on a demo deck: %d %s, want 204", code, body)
	}
	if _, body := do("GET", "/v1/links"); body != `{"links":[["wait02","work01"]]}` {
		t.Errorf("listed: %s", body)
	}
	if _, err := os.Stat(filepath.Join(home, "links.json")); !os.IsNotExist(err) {
		t.Errorf("a demo wrote links.json: %v", err)
	}
}

// A real deck keeps its links in links.json in the data folder; a demo
// keeps them in memory and writes nothing.
func TestOpenLinks(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	b, err := openLinks(false)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := b.Link("k3f9a2", "m7q2xd"); !ok || err != nil {
		t.Fatalf("link: %v %v", ok, err)
	}
	raw, err := os.ReadFile(paths.Links())
	if err != nil || !strings.Contains(string(raw), `"k3f9a2"`) {
		t.Errorf("links.json: %q %v", raw, err)
	}

	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	d, err := openLinks(true)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.Link("k3f9a2", "m7q2xd"); !ok || err != nil {
		t.Fatalf("demo link: %v %v", ok, err)
	}
	if _, err := os.Stat(paths.Links()); !os.IsNotExist(err) {
		t.Errorf("a demo wrote links.json: %v", err)
	}
}
