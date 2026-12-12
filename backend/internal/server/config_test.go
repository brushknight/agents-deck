package server

import (
	"errors"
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
	if c := do(s.LocalHandler(), "POST", "/local/config", `{"op": "set"}`, nil).Code; c == 200 {
		t.Error("served on the dashboard")
	}
	if len(got) != 2 || got[0].Key != "term" || got[1].Port != "/dev/cu.made-up" {
		t.Errorf("edits %+v", got)
	}
}
