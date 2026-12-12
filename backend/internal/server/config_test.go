package server

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// The CLI's config.json edits reach the service on the unix socket only.
func TestConfigEditOnTheSocketOnly(t *testing.T) {
	s, _ := newTestServer()
	var got []ConfigEdit
	s.EditConfig = func(e ConfigEdit) (string, error) {
		got = append(got, e)
		if e.Op == "link-rm" {
			return "", errors.New("/dev/cu.made-up isn't registered")
		}
		return "term = tmux", nil
	}
	w := do(s.UnixHandler(nil), "POST", "/local/config", `{"op": "set", "key": "term", "value": "tmux"}`, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "term = tmux") {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	w = do(s.UnixHandler(nil), "POST", "/local/config", `{"op": "link-rm", "port": "/dev/cu.made-up"}`, nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "isn't registered") {
		t.Fatalf("rm: %d %s", w.Code, w.Body)
	}
	if do(s.UnixHandler(nil), "POST", "/local/config", `nope`, nil).Code != 400 {
		t.Error("a body that isn't an edit")
	}
	// Not on the dashboard, even with a session; not on the network, even
	// to a device that may act or administer.
	web := map[string]string{"Cookie": sessionCookie + "=websession", "Origin": "http://127.0.0.1:7340"}
	if c := do(s.LocalHandler(), "POST", "/local/config", `{"op": "set"}`, web).Code; c != 404 {
		t.Errorf("the dashboard with a session: %d", c)
	}
	for _, dev := range []string{"panel", "boss"} {
		if c := do(s.DeviceHandler(), "POST", "/local/config", `{"op": "set"}`, map[string]string{"Device": dev}).Code; c != 404 {
			t.Errorf("device %s: %d", dev, c)
		}
	}
	if len(got) != 2 || got[0].Key != "term" || got[1].Port != "/dev/cu.made-up" {
		t.Errorf("edits %+v", got)
	}
	// Each edit the service took, made or refused, is in the audit log.
	b, _ := os.ReadFile(s.Audit.Path)
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.Contains(l, `"config `) {
			lines = append(lines, l)
		}
	}
	if len(lines) != 2 || !strings.Contains(lines[0], `"device":"local","action":"config set","status":200,"detail":"term = tmux"`) ||
		!strings.Contains(lines[1], `"device":"local","action":"config link-rm","status":400,"detail":"/dev/cu.made-up"`) {
		t.Errorf("audit:\n%s", b)
	}
}
