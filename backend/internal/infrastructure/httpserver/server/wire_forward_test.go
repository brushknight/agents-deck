package server

// Sending a call on to another machine's agent (<id>@<tag>), as it goes
// over the wire: studio's unix socket, its network listener as a device of
// each scope, its dashboard, and callers that are agents (the edit rule
// runs here first). Two machines on real TLS listeners (actPair): first
// while attic can be reached, then while it can't (the outbox). For each
// request: the status, every header but Date, the body, and the audit
// lines both machines wrote. It pins the forwarding from the outside while
// its HTTP side moves (T01b): any difference is a change in behaviour.
//
// To write testdata/wire-forward.txt again from what the code does now:
//
//	cd backend && go test ./internal/infrastructure/httpserver/server -run TestWireForward -update-forward

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

var updateForward = flag.Bool("update-forward", false, "write testdata/wire-forward.txt from what the code does now")

var (
	fwdKey     = regexp.MustCompile(`("key":"|key )[a-z0-9]{6,}`)
	fwdQueueID = regexp.MustCompile(`\bq[a-z0-9]{6}\b`)
	fwdTime    = regexp.MustCompile(`20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)`)
	fwdRTT     = regexp.MustCompile(`"rttMs":\d+`)
	fwdPort    = regexp.MustCompile(`127\.0\.0\.1:\d+`)
	fwdSince   = regexp.MustCompile(`since (\d{1,2} [A-Z][a-z]{2} )?\d\d:\d\d`)
)

// fwdScrub takes out what changes from run to run: outbox keys, queue ids,
// times (and the away words' clock time), round trips.
var fwdPrint = regexp.MustCompile(`"(fingerprint|caFingerprint)":"sha256:[0-9A-Fa-f:]+"`)

func fwdScrub(s string) string {
	s = fwdKey.ReplaceAllString(s, "${1}<key>")
	s = fwdQueueID.ReplaceAllString(s, "<queued>")
	s = fwdRTT.ReplaceAllString(s, `"rttMs":<n>`)
	s = fwdPort.ReplaceAllString(s, "127.0.0.1:<port>")
	s = fwdSince.ReplaceAllString(s, "since <hh:mm>")
	s = fwdPrint.ReplaceAllString(s, `"${1}":"<print>"`) // each deck's CA is new
	return fwdTime.ReplaceAllString(s, "<now>")
}

// fwdTrail is what a machine wrote to its audit log since the last call, as
// lines, and forgets it.
func fwdTrail(s *Server, who string) []string {
	b, _ := os.ReadFile(s.Audit.Path)
	_ = os.Remove(s.Audit.Path)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, who+" "+fwdScrub(regexp.MustCompile(`^\{"time":"[^"]*",`).ReplaceAllString(l, "{")))
		}
	}
	return out
}

type fwdWire struct {
	a, b            *deck
	local, net, web *httptest.Server
	certs           map[string]*x509.Certificate
	lastKey         string
}

var fwdKeyField = regexp.MustCompile(`"key":"([a-z0-9]{6,})"`)

// send makes one request on via and gives what came back, as lines. via is
// local, web, net:<device> (net: for none), or as:<caller> (a caller the
// listener checked, sent to the API as asDevice sends it: an agent's MCP
// token, say).
func (f *fwdWire) send(t *testing.T, via, method, path, body string) string {
	t.Helper()
	var code int
	hdr := http.Header{}
	var out []byte
	if who, ok := strings.CutPrefix(via, "as:"); ok {
		code, out = asDevice(f.a.s, devices.Device{Name: who, Scope: access.Admin}, method, path, []byte(body))
	} else {
		base := f.local.URL
		switch {
		case strings.HasPrefix(via, "net:"):
			base = f.net.URL
		case via == "web":
			base = f.web.URL
		}
		r, err := http.NewRequest(method, base+"/", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.URL.Path, r.URL.RawPath, r.URL.RawQuery = "", "", ""
		r.URL.Opaque = path
		if body == "" {
			r.Body, r.ContentLength = http.NoBody, 0
		}
		switch {
		case strings.HasPrefix(via, "net:") && via != "net:":
			r.Header.Set("X-Wire-Device", strings.TrimPrefix(via, "net:"))
		case via == "web":
			r.Host = "127.0.0.1:7340"
			r.Header.Set("Cookie", httpserver.SessionCookie("127.0.0.1:7340")+"=wire-session")
			r.Header.Set(httpserver.KeyHeader, webKey)
			r.Header.Set("Origin", "http://127.0.0.1:7340")
		}
		res, err := (&http.Client{Timeout: 30 * time.Second}).Do(r)
		if err != nil {
			t.Fatalf("%s %s %s: %v", via, method, path, err)
		}
		out, _ = io.ReadAll(res.Body)
		res.Body.Close()
		code, hdr = res.StatusCode, res.Header
	}
	if m := fwdKeyField.FindSubmatch(out); m != nil {
		f.lastKey = string(m[1])
	}
	var b strings.Builder
	shown := body
	if len(shown) > 60 {
		shown = fmt.Sprintf("%s… (%d bytes)", strings.Join(strings.Fields(shown[:60]), " "), len(body))
	}
	fmt.Fprintf(&b, "%s %s %s %s\n  -> %d\n", via, method, path, fwdScrub(shown), code)
	keys := make([]string, 0, len(hdr))
	for k := range hdr {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case k == "Date":
			continue
		case k == "Content-Length" && len(hdr[k]) == 1 && hdr[k][0] == fmt.Sprint(len(out)):
			fmt.Fprintf(&b, "  %s: the body's\n", k)
			continue
		}
		fmt.Fprintf(&b, "  %s: %s\n", k, strings.Join(hdr[k], ", "))
	}
	s := fwdScrub(strings.TrimSpace(string(out)))
	if len(s) > 400 {
		s = fmt.Sprintf("%d bytes, sha256 %x", len(s), sha256.Sum256([]byte(s)))
	}
	fmt.Fprintf(&b, "  body: %s\n", s)
	for _, l := range append(fwdTrail(f.a.s, "studio"), fwdTrail(f.b.s, "attic ")...) {
		fmt.Fprintf(&b, "  %s\n", l)
	}
	return b.String()
}

// fwdLive are the calls sent while attic can be reached, on every via.
func fwdLive() [][3]string {
	agent := func(id, call string) string { return "/v1/agents/" + id + "/" + call }
	const there = "k3f9a2@a"
	return [][3]string{
		{"POST", agent(there, "answer"), `{"promptId":"p1","key":"2"}`},
		{"POST", agent(there, "answer"), `{"promptId":"p1","key":"2"}`}, // stale there now
		{"POST", agent(there, "prompt"), `{"text":"run the tests","mode":"now"}`},
		{"POST", agent(there, "prompt"), `{"text":"later","mode":"queue"}`},
		{"POST", agent(there, "interrupt"), ""},
		{"POST", agent(there, "focus"), ""},
		{"GET", agent(there, "queue"), ""},
		{"POST", agent(there, "dismiss"), ""},
		{"POST", agent(there, "resume"), ""},
		{"PUT", agent(there, "rank"), `{"rank": 40}`},
		{"PUT", agent(there, "rank"), `{"rank": "high"}`},
		{"PUT", agent(there, "rank"), `{"rank":` + strings.Repeat(" ", 1025) + `40}`},
		{"PUT", agent(there, "project"), `{"project": "docs"}`},
		{"GET", agent(there, "prompt"), ""},
		{"DELETE", agent(there, "prompt"), ""},
		{"POST", agent(there, "prompt"), `{"text": "` + strings.Repeat("a", 1<<20) + `"}`},
		{"POST", agent(there, "dismiss%3F/interrupt"), ""},
		{"POST", agent(there, ""), ""},
		{"POST", agent(there, "pet/hatch"), ""},
		{"POST", agent(there, "queue/q0none0/cancel"), ""},
		{"GET", "/v1/agents/" + there, ""},
		{"POST", agent("zzzzzz@a", "interrupt"), ""},
		{"POST", agent("k3f9a2@q", "interrupt"), ""},
		{"POST", agent("k3f9a2@", "interrupt"), ""},
		{"POST", agent("k3f9a2@a@a", "interrupt"), ""},
		{"POST", agent("..@a", "interrupt"), ""},
	}
}

// fwdAway are the calls sent while attic can't be reached: the away rule
// refuses some (503, with since when) and keeps the rest in the outbox.
func fwdAway() [][3]string {
	agent := func(id, call string) string { return "/v1/agents/" + id + "/" + call }
	const there = "k3f9a2@a"
	return [][3]string{
		{"POST", agent(there, "answer"), `{"promptId":"p1","key":"1"}`},
		{"POST", agent(there, "interrupt"), ""},
		{"POST", agent(there, "prompt"), `{"text":"run the tests","mode":"now"}`},
		{"POST", agent(there, "prompt"), `{"text":"later","mode":"queue"}`},
		{"GET", agent(there, "queue"), ""},
		{"PUT", agent(there, "rank"), `{"rank": 25}`},
		{"POST", agent(there, "dismiss"), ""},
		{"POST", agent(there, "dismiss%3F/interrupt"), ""},
	}
}

// fwdEditors are callers that are agents: the edit rule runs here, for the
// calling agent, before a rank or project change goes there.
var fwdEditors = []string{"as:mcp:chief/a1b2c3", "as:mcp:chief/d4e5f6", "as:mcp:chief/zzzzzz", "as:mcp:chief"}

func fwdEdits() [][3]string {
	const p = "/v1/agents/k3f9a2@a/"
	return [][3]string{
		{"PUT", p + "rank", `{"rank": 90}`},
		{"PUT", p + "rank", `{"rank": 10}`},
		{"PUT", p + "rank", `{"rank": "high"}`},
		{"PUT", p + "rank", `{"rank":` + strings.Repeat(" ", 1025) + `10}`},
		{"PUT", p + "rank", ``},
		{"PUT", p + "project", `{"project": "docs"}`},
		{"POST", p + "interrupt", ``},
	}
}

func TestWireForward(t *testing.T) {
	a, b, ra, rb, ctl := actPair(t)
	f := &fwdWire{a: a, b: b, certs: map[string]*x509.Certificate{}}
	for _, d := range []struct {
		name  string
		scope access.Scope
	}{{"desk-viewer", access.View}, {"desk-panel", access.Act}, {"desk-boss", access.Admin}} {
		cert, _, _, err := a.s.CA.NewDeviceKey(d.name)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.s.Devices.AddNetwork(d.name, d.scope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw)); err != nil {
			t.Fatal(err)
		}
		f.certs[d.name] = cert
	}
	a.s.WebSessions, a.s.LocalAddr, a.s.Static = httpserver.SessionsWith("wire-session", webKey), "127.0.0.1:7340", fstest.MapFS{"settings.html": {Data: []byte("deck")}}
	// The edit rule's ranks: attic's agent at 30, two of studio's own.
	if err := b.s.Store.SetRank("k3f9a2", 30); err != nil {
		t.Fatal(err)
	}
	a.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "a1b2c3", Title: "lead", Tool: "claude", Status: model.Idle}})
	a.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "d4e5f6", Title: "helper", Tool: "claude", Status: model.Idle}})
	if a.s.Store.SetRank("a1b2c3", 80) != nil || a.s.Store.SetRank("d4e5f6", 20) != nil {
		t.Fatal("ranks")
	}
	waitFor(t, "attic's agent at rank 30 on studio", 3*time.Second, func() bool {
		x, ok := remote(a, "k3f9a2")
		return ok && x.Rank == 30
	})
	unix, dev, web := a.s.UnixHandler(nil), a.s.DeviceHandler(), a.s.LocalHandler()
	f.local = httptest.NewServer(unix)
	f.net = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name := r.Header.Get("X-Wire-Device"); name != "" {
			r.Header.Del("X-Wire-Device")
			r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{f.certs[name]}}}
		}
		dev.ServeHTTP(w, r)
	}))
	f.web = httptest.NewServer(web)
	t.Cleanup(func() { f.local.Close(); f.net.Close(); f.web.Close() })

	// The event stream on studio's socket: it says when attic goes away.
	machines := openMachineEvents(t, f.local.URL)

	_ = fwdTrail(a.s, "")
	_ = fwdTrail(b.s, "")
	var out strings.Builder
	fmt.Fprintf(&out, "# attic can be reached\n")
	for _, via := range []string{"local", "net:desk-viewer", "net:desk-panel", "net:desk-boss", "net:", "web"} {
		ctl.mu.Lock()
		ctl.question = "p1" // the first answer of each lands, the second is stale
		ctl.mu.Unlock()
		for _, c := range fwdLive() {
			if via == "net:" && c[1] != "/v1/agents/k3f9a2@a/answer" && c[1] != "/v1/agents/k3f9a2@a/rank" {
				continue // each is slowed down on purpose: two are enough
			}
			out.WriteString(f.send(t, via, c[0], c[1], c[2]))
		}
		out.WriteString("\n")
	}
	fmt.Fprintf(&out, "# callers that are agents\n")
	for _, via := range fwdEditors {
		for _, c := range fwdEdits() {
			if err := b.s.Store.SetRank("k3f9a2", 30); err != nil {
				t.Fatal(err)
			}
			// The edit rule reads the rank studio has from attic's index:
			// wait for it to arrive.
			waitFor(t, "attic's agent back at rank 30 on studio", 3*time.Second, func() bool {
				x, ok := remote(a, "k3f9a2")
				return ok && x.Rank == 30
			})
			out.WriteString(f.send(t, via, c[0], c[1], c[2]))
		}
	}
	out.WriteString("\n")

	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+awaySlack, func() bool { return !reachable(a, "attic") })
	fmt.Fprintf(&out, "# the stream says attic went away\n  %s\n\n", machines(t))
	_ = fwdTrail(a.s, "")
	_ = fwdTrail(b.s, "")
	fmt.Fprintf(&out, "# attic can't be reached\n")
	for _, via := range []string{"local", "net:desk-panel", "net:desk-boss", "web", "as:mcp:chief/a1b2c3"} {
		for _, c := range fwdAway() {
			out.WriteString(f.send(t, via, c[0], c[1], c[2]))
		}
	}
	out.WriteString("\n# the outbox, on the socket\n")
	out.WriteString(f.send(t, "local", "GET", "/local/outbox", ""))
	out.WriteString(f.send(t, "local", "GET", "/local/machines", ""))
	out.WriteString(f.send(t, "local", "POST", "/local/outbox/cancel", `{"key":"`+f.lastKey+`"}`))
	out.WriteString(f.send(t, "local", "POST", "/local/outbox/cancel", `{"key":"`+f.lastKey+`"}`))
	out.WriteString(f.send(t, "local", "GET", "/local/outbox", ""))

	got := bytes.ReplaceAll([]byte(out.String()), []byte(" \n"), []byte("\n"))
	path := filepath.Join("testdata", "wire-forward.txt")
	if *updateForward {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		for i := 0; i < max(len(g), len(w)); i++ {
			var gl, wl string
			if i < len(g) {
				gl = g[i]
			}
			if i < len(w) {
				wl = w[i]
			}
			if gl != wl {
				t.Fatalf("%s differs from what the code does now, first at line %d:\n got: %s\nwant: %s", path, i+1, gl, wl)
			}
		}
	}
}

// openMachineEvents reads GET /v1/events on base and gives a function that
// waits for the "machines" frame saying a machine can't be reached.
func openMachineEvents(t *testing.T, base string) func(*testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	tr := &http.Transport{}
	r, _ := http.NewRequestWithContext(ctx, "GET", base+"/v1/events", nil)
	res, err := (&http.Client{Transport: tr}).Do(r)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	frames := make(chan string, 64)
	go func() {
		defer close(frames)
		rd := bufio.NewReader(res.Body)
		var event string
		for {
			l, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			l = strings.TrimSuffix(l, "\n")
			switch {
			case strings.HasPrefix(l, "event: "):
				event = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, "data: ") && event == "machines":
				select {
				case frames <- strings.TrimPrefix(l, "data: "):
				default:
				}
			}
		}
	}()
	t.Cleanup(func() { cancel(); res.Body.Close(); tr.CloseIdleConnections() })
	return func(t *testing.T) string {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case d, ok := <-frames:
				if !ok {
					t.Fatal("/v1/events ended")
				}
				if strings.Contains(d, `"reachable":false`) {
					// Its shape: the rest (one way or both, waiting) depends
					// on which relay went down first.
					var m struct {
						Machines []struct {
							Name      string `json:"name"`
							Reachable bool   `json:"reachable"`
						} `json:"machines"`
					}
					if err := json.Unmarshal([]byte(d), &m); err != nil {
						t.Fatal(err)
					}
					return fmt.Sprintf("event: machines | %+v", m.Machines)
				}
			case <-timeout:
				t.Fatal("/v1/events sent no machines frame with attic away")
			}
		}
	}
}
