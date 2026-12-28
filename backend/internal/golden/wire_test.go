package golden

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// The API as it goes over the wire: every /v1 route with a body it takes,
// wrong methods, HEAD and OPTIONS, bodies past each limit and odd paths, on
// the unix socket's handler, on the network listener as a device of each
// scope (and with no certificate), and on the dashboard. For each request:
// the status, every header but Date, the body and the audit lines and
// traffic it left. It pins the listeners and the routes from the outside
// while the HTTP code moves (T01): any difference is a change in behaviour.

// wireVias are the listeners and callers the requests go through.
var wireVias = []string{"local", "net:desk-viewer", "net:desk-panel", "net:desk-boss", "net:", "web"}

// wireReq is one request: method, path (sent as written) and body.
type wireReq struct{ method, path, body string }

// wireRequests is the request set, in the order each listener gets it.
func wireRequests() []wireReq {
	var out []wireReq
	add := func(method, path, body string) { out = append(out, wireReq{method, path, body}) }
	agent := func(id, call string) string { return "/v1/agents/" + id + "/" + call }
	pad := func(n int) string { return strings.Repeat(" ", n) }
	// Reads first.
	for _, r := range sorted(routeCalls) {
		if strings.HasPrefix(r, "GET ") && r != "GET /v1/events" {
			m, p := pathFor(r)
			add(m, p, "")
		}
	}
	// HEAD and OPTIONS.
	add("HEAD", "/v1/state", "")
	add("HEAD", agent(idle, "queue"), "")
	add("OPTIONS", "/v1/state", "")
	add("OPTIONS", agent(idle, "prompt"), "")
	add("OPTIONS", "*", "")
	// Wrong methods.
	add("POST", "/v1/state", "")
	add("POST", "/v1/events", "")
	add("GET", "/v1/order", "")
	add("PUT", "/v1/order", `{"ids": ["k3f9a2"]}`)
	add("DELETE", agent(idle, "prompt"), "")
	add("GET", agent(idle, "prompt"), "")
	add("PATCH", "/v1/links/"+idle+"/"+busy, "")
	add("GET", "/v1/links/"+idle+"/"+busy, "")
	add("POST", "/v1/map", "")
	add("GET", "/v1/map/positions", "")
	add("GET", "/v1/restore", "")
	add("POST", "/v1/accounts", "")
	add("PUT", "/v1/hats", `{"folder": "/work/docs"}`)
	add("GET", agent(idle, "rank"), "")
	add("POST", agent(idle, "rank"), `{"rank": 10}`)
	add("POST", agent(idle, "queue"), "")
	add("GET", agent(idle, "queue/q0none/cancel"), "")
	add("BREW", "/v1/state", "")
	// Bad bodies.
	for _, p := range []string{agent(asking, "answer"), agent(idle, "prompt"), agent(idle, "move"), agent(asking, "attention"),
		agent(idle, "hat"), agent(idle, "handoff"), "/v1/order", "/v1/hats", "/v1/stash", "/v1/magic/view"} {
		add("POST", p, "")
		add("POST", p, "not json")
	}
	add("PUT", agent(idle, "rank"), "")
	add("PUT", agent(idle, "rank"), `{"rank": "high"}`)
	add("PUT", agent(idle, "project"), "")
	add("PUT", agent(idle, "project"), `{"project": 7}`)
	add("PUT", "/v1/map/positions", `{"nope": 1}`)
	add("POST", agent(idle, "prompt"), `{"text": "hi", "mode": "queue", "position": "front"}`)
	add("POST", agent(idle, "prompt"), `{"text": "hi", "interrupt": true}`)
	add("POST", agent(idle, "prompt"), `{"text": "hi", "mode": "type"}`)
	// Bodies past each limit, and just inside it (more at the end).
	add("POST", agent(idle, "prompt"), `{"text": "`+strings.Repeat("a", 3*4000)+`"}`)
	add("POST", agent(idle, "prompt"), `{"text": "hi"}`+pad(3*4000))
	add("POST", "/v1/order", `{"ids": ["`+strings.Repeat("a", 16400)+`"]}`)
	add("POST", "/v1/hats", `{"folder": "/work/docs", "shape": "`+strings.Repeat("c", 4100)+`"}`)
	add("POST", agent(idle, "hat"), `{"shape": "`+strings.Repeat("c", 4100)+`"}`)
	add("POST", "/v1/stash", `{"ids": ["`+strings.Repeat("a", 4100)+`"]}`)
	add("POST", "/v1/magic/view", `{"ids": ["`+strings.Repeat("a", 4100)+`"]}`)
	add("POST", agent(asking, "answer"), `{"promptId": "p1", "key": "`+strings.Repeat("1", 4100)+`"}`)
	add("POST", agent(idle, "move"), `{"slot":`+pad(1024-len(`{"slot":12}`))+`12}`)
	add("POST", agent(idle, "move"), `{"slot":`+pad(1025-len(`{"slot":12}`))+`12}`)
	add("POST", agent(asking, "attention"), `{"slot":`+pad(1025-len(`{"slot":5}`))+`5}`)
	add("POST", agent(idle, "handoff"), `{"account":`+pad(1024-len(`{"account":"personal"}`))+`"personal"}`)
	add("POST", agent(idle, "handoff"), `{"account":`+pad(1025-len(`{"account":"personal"}`))+`"personal"}`)
	add("PUT", agent(idle, "project"), `{"project":`+pad(1024-len(`{"project":"docs"}`))+`"docs"}`)
	add("PUT", agent(idle, "project"), `{"project":`+pad(1025-len(`{"project":"docs"}`))+`"docs"}`)
	add("PUT", agent(idle, "rank"), `{"rank":`+pad(1025-len(`{"rank":60}`))+`60}`)
	add("POST", "/v1/restore", `{"ids": ["`+strings.Repeat("a", 16400)+`"]}`)
	add("POST", "/v1/live/5e551011-aaaa-4bbb-8ccc-dddddddddddd/add", `{"slot":`+pad(1100)+`3}`)
	add("PUT", "/v1/map/positions", `{"zoom": 1, "x": "`+strings.Repeat("x", 256<<10)+`"}`)
	// Odd paths.
	for _, p := range []string{"/v1", "/v1/", "/v1//state", "/v1/state/", "/v1/state?x=1", "/V1/state", "/v1/nothing",
		"/v1/agents", "/v1/agents/", "/v1/agents/" + idle, "/v1/agents/" + idle + "/", "/v1/agents/" + idle + "/../../state",
		"/v1/agents/" + idle + "/queue/", "/v1/./state", "/v1/%73tate", "/v1/agents/" + nobody + "/queue",
		"/v1/agents/w2e4r6@attic/queue", "/v1/links/", "/v1/live/", "/v1/firmware/", "/state", "/"} {
		add("GET", p, "")
	}
	for _, p := range []string{"/v1/agents//focus", "/v1/agents/%6B3f9a2/focus", "/v1/agents/" + idle + "%2Ffocus",
		"/v1/agents/" + idle + "/focus/", "/v1/agents/" + idle + "/focus?x=1", "/v1/agents/" + nobody + "/focus",
		"/v1/agents/w2e4r6@attic/focus", "/v1/agents/" + idle + "@/focus", "/v1/agents/" + idle + "/queue//cancel",
		"/v1/agents/" + idle + "/pet", "/v1/agents/" + idle + "/pet/feed", "/v1/live//add", "/v1/pair"} {
		add("POST", p, "")
	}
	add("PUT", "/v1/agents/w2e4r6@attic/rank", `{"rank": 10}`)
	add("PUT", "/v1/agents/w2e4r6@attic/project", `{"project": "docs"}`)
	add("PUT", "/v1/links/"+idle+"/", "")
	add("DELETE", "/v1/links//"+busy, "")
	// Every write with a body it takes, then the deck as it is after them.
	for _, r := range sorted(routeCalls) {
		if !strings.HasPrefix(r, "GET ") {
			m, p := pathFor(r)
			add(m, p, routeCalls[r].body)
		}
	}
	add("POST", agent(idle, "prompt"), `{"text": "later", "mode": "queue"}`)
	add("POST", agent(busy, "prompt"), `{"text": "later", "mode": "queue"}`)
	add("POST", agent(busy, "prompt"), `{"text": "first", "mode": "queue", "position": "front"}`)
	add("GET", agent(busy, "queue"), "")
	add("POST", agent(busy, "move"), `{"slot": 0}`)
	add("POST", agent(busy, "move"), `{"slot": 255}`)
	add("GET", "/v1/state", "")
	add("GET", "/v1/map", "")
	// Last, so the rows above stay as they were: a body exactly at each
	// limit and one byte past it, the padding inside the JSON value, so only
	// the size decides. The prompt body (3x the prompt's 4000 bytes) and the
	// prompt's text go to an agent that isn't there: read whole, the call
	// gets as far as the agent.
	inPadding := func(key, value string, n int) string {
		return `{"` + key + `":` + pad(n-len(`{"`+key+`":`+value+`}`)) + value + `}`
	}
	add("POST", agent(nobody, "prompt"), inPadding("text", `"hi"`, 3*4000))
	add("POST", agent(nobody, "prompt"), inPadding("text", `"hi"`, 3*4000+1))
	add("POST", agent(nobody, "prompt"), `{"text": "`+strings.Repeat("a", 4000)+`"}`)
	add("POST", agent(nobody, "prompt"), `{"text": "`+strings.Repeat("a", 4001)+`"}`)
	add("PUT", "/v1/map/positions", inPadding("zoom", "1", 256<<10))
	add("PUT", "/v1/map/positions", inPadding("zoom", "1", 256<<10+1))
	stash := func(n int) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf(`"s%02d"`, i)
		}
		return `{"ids": [` + strings.Join(ids, ", ") + `]}`
	}
	add("POST", "/v1/stash", stash(16))
	add("POST", "/v1/stash", stash(17))
	return out
}

// wireDeck is a deck with its three listeners on loopback HTTP servers. The
// network listener's server hands the listener the certificate the
// X-Golden-Device header names, as the TLS layer does once it has checked it.
type wireDeck struct {
	*deck
	local, net, web *httptest.Server
	// scrub, when set, takes out of a body and an audit line what changes
	// from run to run (codes, keys, certificates), before a long body is
	// hashed.
	scrub func(string) string
}

func newWireDeck(t *testing.T) *wireDeck { return newWireDeckWith(t, nil) }

// newWireDeckWith is newWireDeck with setup run on the deck before its
// listeners' handlers are built.
func newWireDeckWith(t *testing.T, setup func(*deck)) *wireDeck {
	d := &wireDeck{deck: newDeck(t, false)}
	if setup != nil {
		setup(d.deck)
	}
	unix := d.handlers().UnixHandler(d.ctl)
	dev := d.handlers().DeviceHandler()
	dash := d.handlers().LocalHandler()
	d.local = httptest.NewServer(unix)
	d.net = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := r.Header.Get("X-Golden-Device"); name != "" {
			r.Header.Del("X-Golden-Device")
			r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{d.certs[name]}}}
		}
		dev.ServeHTTP(w, r)
	}))
	d.web = httptest.NewServer(dash)
	t.Cleanup(func() { d.local.Close(); d.net.Close(); d.web.Close() })
	return d
}

var noRedirect = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// send makes one request on via and gives what came back, as lines.
func (d *wireDeck) send(t *testing.T, via string, q wireReq, n *ids) string {
	t.Helper()
	base := d.local.URL
	switch {
	case strings.HasPrefix(via, "net:"):
		base = d.net.URL
	case via == "web":
		base = d.web.URL
	}
	r, err := http.NewRequest(q.method, base+"/", strings.NewReader(q.body))
	if err != nil {
		t.Fatal(err)
	}
	r.URL.Path, r.URL.RawPath, r.URL.RawQuery = "", "", ""
	r.URL.Opaque = q.path // sent as written: no cleaning, no escaping
	if q.body == "" {
		r.Body, r.ContentLength = http.NoBody, 0
	}
	switch {
	case strings.HasPrefix(via, "net:") && via != "net:":
		r.Header.Set("X-Golden-Device", strings.TrimPrefix(via, "net:"))
	case via == "web":
		r.Host = "127.0.0.1:7340"
		r.Header.Set("Cookie", "agentsterm_session_7340=golden-session")
		r.Header.Set("X-Deck-Key", "golden-key")
		r.Header.Set("Origin", "http://127.0.0.1:7340")
	}
	res, err := noRedirect.Do(r)
	if err != nil {
		t.Fatalf("%s %s %s: %v", via, q.method, q.path, err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var out strings.Builder
	shown := q.body
	if d.scrub != nil {
		shown = d.scrub(shown)
	}
	if len(shown) > 60 {
		shown = fmt.Sprintf("%s… (%d bytes)", strings.Join(strings.Fields(shown[:60]), " "), len(q.body))
	}
	fmt.Fprintf(&out, "%s %s %s %s\n  -> %d\n", via, q.method, q.path, shown, res.StatusCode)
	for _, k := range sortedHeader(res.Header) {
		switch {
		case k == "Date":
			continue
		case k == "Content-Length" && len(res.Header[k]) == 1 && res.Header[k][0] == fmt.Sprint(len(b)):
			// The body's length, which a time in it can change by a byte.
			fmt.Fprintf(&out, "  %s: the body's\n", k)
			continue
		}
		fmt.Fprintf(&out, "  %s: %s\n", k, strings.Join(res.Header[k], ", "))
	}
	body := wireTimes.ReplaceAllString(n.name(queueIDBody.ReplaceAllStringFunc(string(b), func(m string) string {
		return `"id":"` + n.add(strings.TrimSuffix(strings.TrimPrefix(m, `"id":"`), `"`)) + `"`
	})), "<now>")
	if d.scrub != nil {
		body = d.scrub(body)
	}
	if len(body) > 400 {
		body = fmt.Sprintf("%d bytes, sha256 %x", len(body), sha256.Sum256([]byte(body)))
	}
	fmt.Fprintf(&out, "  body: %s\n", strings.TrimSpace(body))
	for _, l := range d.trail(t, n) {
		if d.scrub != nil {
			l = d.scrub(l)
		}
		fmt.Fprintf(&out, "  %s\n", wireTimes.ReplaceAllString(l, "<now>"))
	}
	return out.String()
}

var (
	queueIDBody = regexp.MustCompile(`"id":"q[a-z0-9]{6}"`)
	// wireTimes are times in a body or an audit line: some are stamped from
	// the clock.
	wireTimes = regexp.MustCompile(`20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)
)

func sortedHeader(h http.Header) []string {
	out := make([]string, 0, len(h))
	for k := range h {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// unpairedRequests are what a connection without a certificate tries.
var unpairedRequests = []wireReq{
	{"GET", "/v1/state", ""}, {"HEAD", "/v1/state", ""}, {"OPTIONS", "/v1/state", ""},
	{"POST", "/v1/agents/" + idle + "/prompt", `{"text": "hi"}`}, {"GET", "/v1/agents/" + idle + "/queue", ""},
	{"POST", "/v1/pair", ""}, {"POST", "/v1/pair", `{"code": "wrong", "csr": ""}`}, {"GET", "/v1/pair", ""},
	{"POST", "/v1/pair", `{"code": "` + strings.Repeat("c", 17000) + `"}`},
	{"GET", "/v1/link", ""}, {"GET", "/v1/firmware/board/1.0.0", ""}, {"GET", "/", ""}, {"GET", "/settings.html", ""},
	{"GET", "/v1/../v1/state", ""}, {"POST", "/node/v1/call", `{}`}, {"GET", "/admin/v1/settings", ""},
}

func TestWire(t *testing.T) {
	var b strings.Builder
	for _, via := range wireVias {
		d := newWireDeck(t)
		n := &ids{}
		fmt.Fprintf(&b, "# %s\n", via)
		reqs := wireRequests()
		if via == "net:" {
			reqs = unpairedRequests // each is slowed down on purpose
		}
		for _, q := range reqs {
			b.WriteString(d.send(t, via, q, n))
		}
		b.WriteString("\n")
	}
	check(t, "wire-http.txt", tidy(b.String()))
}
