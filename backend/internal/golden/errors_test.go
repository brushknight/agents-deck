package golden

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
)

// errCase is one request that fails: on the network listener as a device
// ("net:<device>", "net:" for no certificate), on the dashboard ("web", or
// "web-raw" with only the headers given), or on the socket ("local").
type errCase struct {
	via, method, path, body string
	hdr                     map[string]string
}

var errCases = []errCase{
	// The network listener.
	{via: "net:", method: "GET", path: "/v1/state"},
	{via: "net:", method: "POST", path: "/v1/pair", body: `not json`},
	{via: "net:", method: "POST", path: "/v1/pair", body: `{"code": "wrong", "csr": ""}`},
	{via: "net:desk-panel", method: "GET", path: "/settings.html"},
	{via: "net:desk-viewer", method: "POST", path: "/v1/agents/" + idle + "/focus"},
	{via: "net:desk-panel", method: "POST", path: "/v1/agents/" + idle + "/dismiss"},
	{via: "net:desk-panel", method: "GET", path: "/v1/live"},
	// The dashboard.
	{via: "web-raw", method: "GET", path: "/v1/state", hdr: map[string]string{"Host": "192.0.2.10:7340"}},
	{via: "web-raw", method: "GET", path: "/v1/state"},
	{via: "web-raw", method: "POST", path: "/v1/agents/" + idle + "/focus", hdr: map[string]string{"Cookie": "agentsterm_session_7340=golden-session", "X-Deck-Key": "golden-key"}},
	{via: "web-raw", method: "GET", path: "/v1/state", hdr: map[string]string{"Cookie": "agentsterm_session_7340=golden-session"}},
	{via: "web-raw", method: "GET", path: "/v1/state", hdr: map[string]string{"Cookie": "agentsterm_session_7340=golden-session", "X-Deck-Key": "golden-key", "Origin": "http://127.0.0.1:3000"}},
	{via: "web-raw", method: "POST", path: "/session", body: `{"code": "wrong", "next": "//evil.example/x"}`, hdr: map[string]string{"Origin": "http://127.0.0.1:7340"}},
	{via: "web-raw", method: "POST", path: "/session", body: `{"code": "wrong"}`},
	{via: "web-raw", method: "POST", path: "/session/end-all", hdr: map[string]string{"Cookie": "agentsterm_session_7340=golden-session", "Origin": "http://127.0.0.1:7340"}},
	{via: "web", method: "GET", path: "/admin/v1/settings"},
	{via: "web-raw", method: "GET", path: "/mcp"},
	{via: "web-raw", method: "POST", path: "/mcp", body: `{"jsonrpc": "2.0", "id": 1, "method": "ping"}`, hdr: map[string]string{"Origin": "http://192.0.2.10"}},
	{via: "web-raw", method: "POST", path: "/mcp", body: `{"jsonrpc": "2.0", "id": 1, "method": "ping"}`},
	// Routing.
	{via: "local", method: "POST", path: "/v1/nothing"},
	{via: "local", method: "GET", path: "/v1/order"},
	// Answer.
	{via: "local", method: "POST", path: "/v1/agents/" + asking + "/answer", body: `not json`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/answer", body: `{"promptId": "p1", "key": "1"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + asking + "/answer", body: `{"promptId": "p0", "key": "1"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + asking + "/answer", body: `{"promptId": "p1", "key": "9"}`},
	// Prompt.
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `not json`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "hi", "mode": "later"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "hi", "mode": "queue", "interrupt": true}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "hi", "mode": "queue", "position": "middle"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "  "}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "` + strings.Repeat("a", 4001) + `"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "bell\u0007"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/prompt", body: `{"text": "hi"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + busy + "/prompt", body: `{"text": "hi"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + asking + "/prompt", body: `{"text": "hi"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + exited + "/prompt", body: `{"text": "hi"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + byHand + "/prompt", body: `{"text": "hi"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + exited + "/prompt", body: `{"text": "hi", "mode": "queue"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/prompt", body: `{"text": "hi", "mode": "queue"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + asking + "/prompt", body: `{"text": "hi", "mode": "type"}`},
	// The queue.
	{via: "local", method: "GET", path: "/v1/agents/" + nobody + "/queue"},
	{via: "local", method: "POST", path: "/v1/agents/" + busy + "/queue/q0none/cancel"},
	// Places on the deck.
	{via: "local", method: "POST", path: "/v1/order", body: `{"ids": []}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/move", body: `{"slot": 256}`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/move", body: `{"slot": 3}`},
	{via: "local", method: "POST", path: "/v1/agents/" + asking + "/attention", body: `{"slot": 17}`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/attention", body: `{"slot": 2}`},
	{via: "local", method: "POST", path: "/v1/agents/" + exited + "/attention", body: `{"slot": 2}`},
	// Hats.
	{via: "local", method: "POST", path: "/v1/hats", body: `{"shape": "cap"}`},
	{via: "local", method: "POST", path: "/v1/hats", body: `{"folder": "/work/docs"}`},
	{via: "local", method: "POST", path: "/v1/hats", body: `{"folder": "/work/docs", "shape": "sombrero"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/hat", body: `{"shape": "cap"}`},
	// Live sessions, resume, pets, handoff.
	{via: "local", method: "POST", path: "/v1/live/unknown-session/add"},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/resume"},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/pet/hatch"},
	{via: "local", method: "POST", path: "/v1/agents/" + busy + "/pet/hatch"},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/handoff", body: `{}`},
	{via: "local", method: "POST", path: "/v1/agents/" + nobody + "/handoff", body: `{"account": "personal"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/handoff", body: `{"account": "elsewhere"}`},
	// The magic trick.
	{via: "local", method: "POST", path: "/v1/stash", body: `{}`},
	{via: "local", method: "POST", path: "/v1/stash", body: `{"all": true}`},
	{via: "local", method: "POST", path: "/v1/stash", body: `{"ids": ["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q"]}`},
	// Links, ranks, projects, the map.
	{via: "local", method: "PUT", path: "/v1/links/" + idle + "/" + idle},
	{via: "local", method: "PUT", path: "/v1/links/" + idle + "/Not-An-Id"},
	{via: "local", method: "PUT", path: "/v1/links/" + idle + "/" + nobody},
	{via: "local", method: "DELETE", path: "/v1/links/" + idle + "/" + busy},
	{via: "local", method: "PUT", path: "/v1/agents/" + idle + "/rank", body: `{"rank": 101}`},
	{via: "local", method: "PUT", path: "/v1/agents/" + nobody + "/rank", body: `{"rank": 10}`},
	{via: "local", method: "PUT", path: "/v1/agents/" + idle + "/project", body: `{}`},
	{via: "local", method: "PUT", path: "/v1/agents/" + idle + "/project", body: `{"project": "nowhere"}`},
	{via: "local", method: "PUT", path: "/v1/agents/" + nobody + "/project", body: `{"project": "docs"}`},
	{via: "local", method: "PUT", path: "/v1/map/positions", body: `not json`},
	{via: "local", method: "PUT", path: "/v1/map/positions", body: `{"zoom": 9}`},
}

// bareCases run on a deck with only the core controller: no prompts, queue,
// hats, pets, links or map positions behind the API.
var bareCases = []errCase{
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "hi"}`},
	{via: "local", method: "POST", path: "/v1/restore", body: `{}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/handoff", body: `{"account": "personal"}`},
	{via: "local", method: "POST", path: "/v1/live/5e551011-aaaa-4bbb-8ccc-dddddddddddd/add"},
	{via: "local", method: "POST", path: "/v1/hats", body: `{"folder": "/work/docs", "shape": "cap"}`},
	{via: "local", method: "POST", path: "/v1/agents/" + idle + "/pet/hatch"},
	{via: "local", method: "PUT", path: "/v1/links/" + idle + "/" + busy},
	{via: "local", method: "PUT", path: "/v1/map/positions", body: `{"zoom": 1}`},
	{via: "local", method: "GET", path: "/v1/live"},
}

// coreCtl is the Controller alone: none of the optional abilities.
type coreCtl struct{ f *fakeCtl }

func (c coreCtl) Answer(id, p, k string) error { return c.f.Answer(id, p, k) }
func (c coreCtl) Focus(id string) error        { return c.f.Focus(id) }
func (c coreCtl) Interrupt(id string) error    { return c.f.Interrupt(id) }
func (c coreCtl) Dismiss(id string) error      { return c.f.Dismiss(id) }
func (c coreCtl) Resume(id string) error       { return c.f.Resume(id) }

func (d *deck) run(c errCase) *httptest.ResponseRecorder {
	switch {
	case strings.HasPrefix(c.via, "net:"):
		return d.device(strings.TrimPrefix(c.via, "net:"), c.method, c.path, c.body)
	case c.via == "web":
		return d.web(c.method, c.path, c.body)
	case c.via == "web-raw":
		return d.webWith(c.method, c.path, c.body, c.hdr)
	}
	return d.local(c.method, c.path, c.body, c.hdr)
}

func errLine(c errCase, w *httptest.ResponseRecorder) string {
	b := c.body
	if len(b) > 60 {
		b = b[:60] + "…"
	}
	for _, k := range sorted(c.hdr) {
		b += " [" + k + ": " + c.hdr[k] + "]"
	}
	return fmt.Sprintf("%-15s %s %s %s -> %d %s\n", c.via, c.method, c.path, strings.TrimSpace(b), w.Code, body(w.Body.Bytes()))
}

// The status and sentence of every error path a caller can reach cheaply.
// Each case runs on a fresh deck.
func TestErrors(t *testing.T) {
	var b strings.Builder
	for _, c := range errCases {
		b.WriteString(errLine(c, newDeck(t, false).run(c)))
	}
	b.WriteString("\n# a deck with only the core controller\n")
	for _, c := range bareCases {
		d := newDeck(t, false)
		d.srv.Ctl = coreCtl{d.ctl}
		d.srv.Queue, d.srv.Hats, d.srv.Pets, d.srv.Links, d.srv.Positions = nil, nil, nil, nil, nil
		b.WriteString(errLine(c, d.run(c)))
	}
	check(t, "errors-http.txt", tidy(b.String()))
}

var _ controller.Controller = coreCtl{}
