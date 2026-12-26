package app

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The unix socket's hooks and the CLI's starts go to the deck's own
// controller on a real deck: an unknown agent's hook is refused and a
// start in a folder that isn't there is refused, in the daemon's words. On
// a demo deck, which has no controller of its own, they go to the demo's
// stand-in: hooks are taken and nothing starts.
func TestUnixSocketController(t *testing.T) {
	for _, c := range []struct {
		demo        bool
		hook, start string
	}{
		{false, "400 {\"error\":\"no such agent\"}", "400 {\"error\":\"not a directory: /made-up/none\"}"},
		{true, "204 ", "400 {\"error\":\"demo mode: agents can't be created\"}"},
	} {
		w := wireDeck(t, c.demo)
		h := w.web.unixHandler(w.agents.Local, w.agents.Ctl)
		for _, call := range []struct{ path, body, want string }{
			{"/hook?agent=zzzzzz", `{"hook_event_name": "Stop"}`, c.hook},
			{"/local/agents", `{"dir": "/made-up/none"}`, c.start},
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, call.path, strings.NewReader(call.body)))
			if got := strconv.Itoa(rec.Code) + " " + strings.TrimSpace(rec.Body.String()); got != call.want {
				t.Errorf("demo %v, %s: %q, want %q", c.demo, call.path, got, call.want)
			}
		}
	}
}
