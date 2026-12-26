package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/attach"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// fakePane is attic's agent k3f9a2's terminal: the tests set its lines and
// end it; it keeps what was typed and every resize.
type fakePane struct {
	mu      sync.Mutex
	lines   []string
	cols    int
	gone    bool
	typed   []byte
	resizes [][2]int
	back    int // GiveBack calls
}

func (p *fakePane) GiveBack() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.back++
	return nil
}

func (p *fakePane) Screen(agent string) (panes.Screen, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if agent != "k3f9a2" || p.gone {
		return panes.Screen{}, panes.ErrGone
	}
	return panes.Screen{Lines: append([]string(nil), p.lines...), Cols: p.cols, Rows: len(p.lines), CursorX: 2, CursorY: len(p.lines) - 1}, nil
}

func (p *fakePane) Type(agent string, keys []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.typed = append(p.typed, keys...)
	return nil
}

func (p *fakePane) Resize(agent string, cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resizes = append(p.resizes, [2]int{cols, rows})
	return nil
}

func (p *fakePane) set(lines ...string) {
	p.mu.Lock()
	p.lines = lines
	p.mu.Unlock()
}

func (p *fakePane) seen() (typed string, resizes [][2]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.typed), append([][2]int(nil), p.resizes...)
}

// attachPair: studio (a) attaches to attic's (b) agent k3f9a2, whose
// terminal is pane. local is studio's unix socket, served on loopback TCP
// for the test.
func attachPair(t *testing.T) (a, b *deck, ra, rb *relay, pane *fakePane, local string) {
	t.Helper()
	fast(t)
	old := []time.Duration{rule.ScreenEvery, rule.PingEvery, rule.DeadAfter}
	rule.ScreenEvery, rule.PingEvery, rule.DeadAfter = 20*time.Millisecond, 200*time.Millisecond, time.Second
	t.Cleanup(func() { rule.ScreenEvery, rule.PingEvery, rule.DeadAfter = old[0], old[1], old[2] })
	t.Cleanup(func() { // the streams end (their viewers are closed) before the timings go back
		for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
			if a.s.Node.Attached() == 0 && b.s.Node.Attached() == 0 {
				return
			}
		}
	})
	a, b, ra, rb, _ = pair(t)
	a.s.Node.Exec, b.s.Node.Exec = nil, nil
	pane = &fakePane{cols: 120, lines: []string{"\x1b[32mclaude\x1b[0m ready", "> "}}
	b.s.Node.Panes = pane
	b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "shop api", Tool: "claude", Status: model.Idle}})
	runNode(t, a)
	runNode(t, b)
	waitFor(t, "both online", 2*time.Second, func() bool { return reachable(a, "attic") && reachable(b, "studio") })
	waitFor(t, "attic's agent on studio", 2*time.Second, func() bool { _, ok := remote(a, "k3f9a2"); return ok })
	srv := httptest.NewServer(a.s.UnixHandler(nil))
	t.Cleanup(srv.Close)
	return a, b, ra, rb, pane, strings.TrimPrefix(srv.URL, "http://")
}

// viewer is agentctl's side of a stream, on studio's socket.
type viewer struct {
	t     *testing.T
	conn  net.Conn
	br    *bufio.Reader
	hello attach.HelloBody
}

// open asks studio's socket for a stream, as agentctl attach does; code
// and msg are the refusal when it didn't open.
func open(t *testing.T, local, agent string, mode rule.Mode, cols, rows int) (v *viewer, code int, msg string) {
	t.Helper()
	conn, err := net.Dial("tcp", local)
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"agent": {agent}, "mode": {string(mode)}, "cols": {fmt.Sprint(cols)}, "rows": {fmt.Sprint(rows)}}
	fmt.Fprintf(conn, "POST /local/attach?%s HTTP/1.1\r\nHost: agentctl\r\nConnection: Upgrade\r\nUpgrade: deck-attach\r\nContent-Length: 0\r\n\r\n", q.Encode())
	br := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		var e struct{ Error string }
		_ = json.NewDecoder(resp.Body).Decode(&e)
		conn.Close()
		return nil, resp.StatusCode, e.Error
	}
	t.Cleanup(func() { conn.Close() })
	v = &viewer{t: t, conn: conn, br: br}
	f := v.next()
	if v.hello, err = attach.ReadHello(f); err != nil {
		t.Fatalf("first frame: %q %v", f.Kind, err)
	}
	return v, http.StatusSwitchingProtocols, ""
}

func (v *viewer) next() attach.Frame {
	v.t.Helper()
	_ = v.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	f, err := attach.ReadFrame(v.br, rule.MaxScreenFrame)
	if err != nil {
		v.t.Fatalf("reading the stream: %v", err)
	}
	return f
}

// screen waits for a screen that ok takes.
func (v *viewer) screen(what string, ok func(panes.Screen) bool) panes.Screen {
	v.t.Helper()
	for until := time.Now().Add(10 * time.Second); ; {
		if time.Now().After(until) {
			v.t.Fatalf("%s: no such screen", what)
		}
		f := v.next()
		switch f.Kind {
		case attach.Screen:
			s, err := attach.ReadScreen(f)
			if err != nil {
				v.t.Fatal(err)
			}
			if ok(s) {
				return s
			}
		case attach.End:
			v.t.Fatalf("%s: the stream ended: %s", what, f.Payload)
		}
	}
}

// end waits for the stream's End and gives why.
func (v *viewer) end() string {
	v.t.Helper()
	for until := time.Now().Add(10 * time.Second); ; {
		if time.Now().After(until) {
			v.t.Fatal("the stream didn't end")
		}
		if f := v.next(); f.Kind == attach.End {
			return string(f.Payload)
		}
	}
}

func (v *viewer) send(f attach.Frame) {
	v.t.Helper()
	if err := attach.WriteFrame(v.conn, f); err != nil {
		v.t.Fatal(err)
	}
}

func auditOf(d *deck) string {
	b, _ := os.ReadFile(d.s.Audit.Path)
	return string(b)
}

func has(lines []string, s string) bool {
	for _, l := range lines {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

func TestAttachViewShowsTheScreen(t *testing.T) {
	a, b, _, _, pane, local := attachPair(t)
	v, code, msg := open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	if v.hello.Machine != "attic" || v.hello.Agent != "k3f9a2" || v.hello.Title != "shop api" || v.hello.Typing {
		t.Fatalf("hello: %+v", v.hello)
	}
	v.screen("first screen", func(s panes.Screen) bool { return has(s.Lines, "\x1b[32mclaude\x1b[0m ready") })
	pane.set("running the tests", "> ")
	v.screen("the change", func(s panes.Screen) bool { return has(s.Lines, "running the tests") })
	// Keys from a viewer that only watches reach nothing.
	v.send(attach.Frame{Kind: attach.Keys, Payload: []byte("rm -rf\r")})
	v.send(attach.Frame{Kind: attach.Detach})
	if why := v.end(); why != attach.WhyDetached {
		t.Fatalf("end: %q", why)
	}
	if typed, resizes := pane.seen(); typed != "" || len(resizes) != 0 {
		t.Fatalf("a viewer reached the agent: %q %v", typed, resizes)
	}
	waitFor(t, "attic's audit", time.Second, func() bool {
		return strings.Contains(auditOf(b), "viewing ended after")
	})
	log := auditOf(b)
	for _, want := range []string{`"action":"attach k3f9a2","status":200,"detail":"from studio, asked by local@studio: viewing started"`, "viewing ended after", ": detached"} {
		if !strings.Contains(log, want) {
			t.Errorf("attic audit lacks %q:\n%s", want, log)
		}
	}
	if log := auditOf(a); !strings.Contains(log, `"action":"forward attach k3f9a2@a","status":200,"detail":"view: opened on attic"`) {
		t.Errorf("studio audit:\n%s", log)
	}
}

func TestAttachResize(t *testing.T) {
	_, _, _, _, pane, local := attachPair(t)
	long := strings.Repeat("x", 120)
	lines := []string{}
	for i := range 40 {
		lines = append(lines, fmt.Sprintf("%02d %s", i, long))
	}
	pane.set(lines...)
	v, code, msg := open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	s := v.screen("fitted", func(s panes.Screen) bool { return s.Rows == 24 })
	if s.Cols != 80 || !strings.HasPrefix(s.Lines[0], "16 ") || len(rule.Plain(s.Lines[0])) != 80 || s.CursorY != 23 {
		t.Fatalf("80x24 view of a 120x40 pane: cols %d first %q cursor %d", s.Cols, s.Lines[0][:8], s.CursorY)
	}
	v.send(attach.SizeFrame(40, 10))
	s = v.screen("resized", func(s panes.Screen) bool { return s.Rows == 10 })
	if s.Cols != 40 || len(rule.Plain(s.Lines[9])) != 40 || !strings.HasPrefix(s.Lines[9], "39 ") {
		t.Fatalf("40x10: cols %d last %q", s.Cols, s.Lines[9])
	}
	if _, resizes := pane.seen(); len(resizes) != 0 {
		t.Fatalf("watching resized the agent's window: %v", resizes)
	}
	v.send(attach.Frame{Kind: attach.Detach})
	v.end()

	// Typing, the viewer's size is the window's, as for a tmux client; it
	// goes back to tmux's own sizing when the viewer leaves.
	v, code, msg = open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v.send(attach.SizeFrame(100, 30))
	v.screen("resized", func(s panes.Screen) bool { return s.Rows == 30 })
	v.send(attach.Frame{Kind: attach.Detach})
	v.end()
	waitFor(t, "window given back", time.Second, func() bool {
		_, r := pane.seen()
		return len(r) == 2 && r[0] == [2]int{100, 30} && r[1] == [2]int{0, 0}
	})
}

func TestAttachTypingNeedsAct(t *testing.T) {
	_, b, _, _, pane, local := attachPair(t)
	if err := b.s.Devices.SetScope("studio", access.View); err != nil {
		t.Fatal(err)
	}
	v, code, msg := open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v != nil || code != http.StatusForbidden || !strings.Contains(msg, "typing needs act") || !strings.Contains(msg, "agentctl attach --view") {
		t.Fatalf("typing with view: %d %q", code, msg)
	}
	if !strings.Contains(auditOf(b), `"action":"attach k3f9a2","status":403,"detail":"from studio, asked by local@studio: refused: view, needs act"`) {
		t.Errorf("attic audit:\n%s", auditOf(b))
	}
	// Watching is still allowed.
	v, code, msg = open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("view with view: %d %s", code, msg)
	}
	v.send(attach.Frame{Kind: attach.Detach})
	v.end()

	if err := b.s.Devices.SetScope("studio", access.Act); err != nil {
		t.Fatal(err)
	}
	v, code, msg = open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v == nil || !v.hello.Typing {
		t.Fatalf("typing with act: %d %s", code, msg)
	}
	v.send(attach.Frame{Kind: attach.Keys, Payload: []byte("yes")})
	v.send(attach.Frame{Kind: attach.Keys, Payload: []byte("\r")})
	waitFor(t, "keys typed", time.Second, func() bool { typed, _ := pane.seen(); return typed == "yes\r" })
	v.send(attach.Frame{Kind: attach.Detach})
	v.end()
	waitFor(t, "audited", time.Second, func() bool { return strings.Contains(auditOf(b), "typing ended after") })
	for _, want := range []string{"asked by local@studio: typing started", "; typed 4 bytes in 2 frames"} {
		if !strings.Contains(auditOf(b), want) {
			t.Errorf("attic audit lacks %q:\n%s", want, auditOf(b))
		}
	}
}

func TestAttachDetachAndDrop(t *testing.T) {
	_, b, _, rb, _, local := attachPair(t)
	v, code, msg := open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	waitFor(t, "a stream on attic", time.Second, func() bool { return b.s.Node.Streams() == 1 })
	v.send(attach.Frame{Kind: attach.Detach})
	if why := v.end(); why != attach.WhyDetached {
		t.Fatalf("detach: %q", why)
	}
	waitFor(t, "attic let it go", time.Second, func() bool { return b.s.Node.Streams() == 0 })

	// agentctl killed: its side closes without a word. Attic lets it go too.
	v, _, _ = open(t, local, "k3f9a2@a", rule.View, 80, 24)
	waitFor(t, "a stream on attic", time.Second, func() bool { return b.s.Node.Streams() == 1 })
	v.conn.Close()
	waitFor(t, "attic let it go", 2*time.Second, func() bool { return b.s.Node.Streams() == 0 })

	// The link drops under a stream: the viewer is told, and attic lets it go.
	v, code, msg = open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v.screen("a screen", func(panes.Screen) bool { return true })
	rb.down()
	if why := v.end(); !strings.Contains(why, "dropped") || !strings.Contains(why, "attic") {
		t.Fatalf("drop: %q", why)
	}
	waitFor(t, "attic let it go", 3*time.Second, func() bool { return b.s.Node.Streams() == 0 })
	// While attic is out of reach, a stream is refused at once.
	waitFor(t, "attic out of reach", 3*time.Second, func() bool {
		_, code, _ := open(t, local, "k3f9a2@a", rule.View, 80, 24)
		return code == http.StatusServiceUnavailable
	})
}

// A link that goes silent (no close, no frames) ends the stream after
// DeadAfter, with a line that says so.
func TestAttachSilentLinkEnds(t *testing.T) {
	_, _, _, rb, pane, local := attachPair(t)
	v, code, msg := open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v.screen("a screen", func(panes.Screen) bool { return true })
	rb.hold() // connections stay open, nothing more goes through
	pane.set("never seen")
	start := time.Now()
	why := v.end()
	// Whichever notices first: no frame for DeadAfter, or attic out of reach.
	if !strings.Contains(why, "attic") || !strings.Contains(why, "the link dropped") || time.Since(start) > 3*rule.DeadAfter {
		t.Fatalf("silent link: %q after %s", why, time.Since(start))
	}
}

// A machine that takes the request and never answers: the stream isn't
// left waiting.
func TestAttachOpenGivesUp(t *testing.T) {
	_, _, _, rb, _, local := attachPair(t)
	old := node.AttachOpenWait
	node.AttachOpenWait = 300 * time.Millisecond
	t.Cleanup(func() { node.AttachOpenWait = old })
	rb.hold()
	start := time.Now()
	_, code, msg := open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if code != http.StatusBadGateway || time.Since(start) > 3*time.Second {
		t.Fatalf("silent machine: %d %q after %s", code, msg, time.Since(start))
	}
}

func TestAttachEndsWhenTheAgentEnds(t *testing.T) {
	_, b, _, _, pane, local := attachPair(t)
	v, code, msg := open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v.screen("a screen", func(panes.Screen) bool { return true })
	pane.mu.Lock()
	pane.gone = true
	pane.mu.Unlock()
	if why := v.end(); why != attach.WhyEnded {
		t.Fatalf("end: %q", why)
	}
	waitFor(t, "attic let it go", time.Second, func() bool { return b.s.Node.Streams() == 0 })
	// An agent that isn't running there can't be attached to.
	b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "m4n5b6", Title: "old", Tool: "claude", Status: model.Exited}})
	if _, code, msg := open(t, local, "m4n5b6@a", rule.View, 80, 24); code != http.StatusConflict || !strings.Contains(msg, "isn't running on attic") {
		t.Fatalf("ended agent: %d %s", code, msg)
	}
	if _, code, msg := open(t, local, "zzzzzz@a", rule.View, 80, 24); code != http.StatusNotFound {
		t.Fatalf("unknown agent: %d %s", code, msg)
	}
	if _, code, msg := open(t, local, "zzzzzz@q", rule.View, 80, 24); code != http.StatusNotFound || !strings.Contains(msg, "no machine of this workspace") {
		t.Fatalf("unknown machine: %d %s", code, msg)
	}
}

// attic's side, called as studio straight on the node link: what a peer
// that skips studio's own checks could send.
func direct(t *testing.T, a *deck, agent string, mode rule.Mode, body io.Reader) *http.Response {
	t.Helper()
	x, _ := a.s.Node.Get("attic")
	c, err := a.s.Node.StreamClient(x)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.CloseIdleConnections)
	q := url.Values{"agent": {agent}, "mode": {string(mode)}, "by": {"local@studio"}, "scope": {"admin"}}
	req, _ := http.NewRequest("POST", "https://"+x.Address+"/node/v1/attach?"+q.Encode(), body)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// endOf reads frames from a stream's answer until its End.
func endOf(t *testing.T, r io.Reader) string {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); ; {
		if time.Now().After(until) {
			t.Fatal("the stream didn't end")
		}
		f, err := attach.ReadFrame(r, rule.MaxScreenFrame)
		if err != nil {
			t.Fatalf("no end: %v", err)
		}
		if f.Kind == attach.End {
			return string(f.Payload)
		}
	}
}

func TestAttachFloodIsBounded(t *testing.T) {
	a, b, _, _, pane, local := attachPair(t)
	// Through studio: studio's own meter stops it before attic sees the rest.
	v, code, msg := open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	chunk := bytes.Repeat([]byte("a"), rule.MaxInputFrame)
	go func() {
		for range 64 { // 256 KiB at once, four times the burst
			if attach.WriteFrame(v.conn, attach.Frame{Kind: attach.Keys, Payload: chunk}) != nil {
				return
			}
		}
	}()
	t0 := time.Now()
	if why := v.end(); why != "typed too fast" {
		t.Fatalf("flood through studio: %q", why)
	}
	waitFor(t, "attic let it go", 2*time.Second, func() bool { return b.s.Node.Streams() == 0 })
	typed, _ := pane.seen() // what was on its way to attic is in too
	if allowed := rule.InputBurst + int(rule.InputRate*time.Since(t0).Seconds()); len(typed) > allowed {
		t.Fatalf("%d bytes reached the agent, more than %d", len(typed), allowed)
	}

	// Straight to attic, past studio: attic's own meter stops it.
	before, t1 := len(typed), time.Now()
	pr, pw := io.Pipe()
	resp := direct(t, a, "k3f9a2", rule.Type, pr)
	if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 2 {
		t.Fatalf("direct: %s %d", resp.Proto, resp.StatusCode)
	}
	go func() {
		for range 64 {
			if attach.WriteFrame(pw, attach.Frame{Kind: attach.Keys, Payload: chunk}) != nil {
				return
			}
		}
	}()
	if why := endOf(t, resp.Body); why != "typed too fast" {
		t.Fatalf("flood straight to attic: %q", why)
	}
	pw.Close()
	typed, _ = pane.seen()
	if allowed := rule.InputBurst + int(rule.InputRate*time.Since(t1).Seconds()); len(typed)-before > allowed {
		t.Fatalf("%d bytes reached the agent, more than %d", len(typed)-before, allowed)
	}
	waitFor(t, "audited", time.Second, func() bool { return strings.Contains(auditOf(b), "typed too fast; typed") })

	// A frame bigger than the limit ends it, unread.
	pr2, pw2 := io.Pipe()
	resp = direct(t, a, "k3f9a2", rule.Type, pr2)
	go func() {
		_ = attach.WriteFrame(pw2, attach.Frame{Kind: attach.Keys, Payload: bytes.Repeat([]byte("b"), rule.MaxInputFrame+1)})
	}()
	if why := endOf(t, resp.Body); why != "a frame was too big" {
		t.Fatalf("big frame: %q", why)
	}
	pw2.Close()
	waitFor(t, "attic let them go", 2*time.Second, func() bool { return b.s.Node.Streams() == 0 })

	// One machine holds at most MaxStreamsPerMachine streams at once.
	var pipes []*io.PipeWriter
	for range rule.MaxStreamsPerMachine {
		pr, pw := io.Pipe()
		pipes = append(pipes, pw)
		if resp := direct(t, a, "k3f9a2", rule.View, pr); resp.StatusCode != http.StatusOK {
			t.Fatalf("stream within the limit: %d", resp.StatusCode)
		}
	}
	pr3, pw3 := io.Pipe()
	defer pw3.Close()
	if resp := direct(t, a, "k3f9a2", rule.View, pr3); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("one stream too many: %d", resp.StatusCode)
	}
	for range 3 { // refused too, and not each one in the audit log
		if resp := direct(t, a, "k3f9a2", rule.View, http.NoBody); resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("one stream too many: %d", resp.StatusCode)
		}
	}
	if n := strings.Count(auditOf(b), "refused: too many streams"); n != 1 {
		t.Errorf("%d audit lines for 4 refusals", n)
	}
	for _, pw := range pipes {
		pw.Close()
	}
	waitFor(t, "attic let them go", 2*time.Second, func() bool { return b.s.Node.Streams() == 0 })
}

func TestAttachNeverGoesOn(t *testing.T) {
	a, b, _, _, pane, _ := attachPair(t)
	// A stream request for another machine's agent (as attic knows it) is
	// refused: attic shows only its own.
	resp := direct(t, a, "k3f9a2@s", rule.View, http.NoBody)
	var e struct{ Error string }
	_ = json.NewDecoder(resp.Body).Decode(&e)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(e.Error, "never goes on to a third machine") {
		t.Fatalf("relay: %d %q", resp.StatusCode, e.Error)
	}
	if !strings.Contains(auditOf(b), `"action":"attach k3f9a2@s","status":400,"detail":"from studio, asked by local@studio: refused: never goes on to a third machine"`) {
		t.Errorf("attic audit:\n%s", auditOf(b))
	}
	// The route that opens a stream to another machine is the unix
	// socket's only: the network listener doesn't serve it, to a machine or
	// anyone.
	x, _ := a.s.Node.Get("attic")
	c, _ := a.s.Node.Client(x)
	t.Cleanup(c.CloseIdleConnections)
	r2, err := c.Post("https://"+x.Address+"/local/attach?agent=k3f9a2&mode=view", "application/octet-stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode == http.StatusOK || r2.StatusCode == http.StatusSwitchingProtocols {
		t.Fatalf("/local/attach on the network listener: %d", r2.StatusCode)
	}
	if typed, _ := pane.seen(); typed != "" {
		t.Fatal("typed")
	}
}

// Only machines may open a stream, and only on HTTP/2.
func TestAttachOnlyMachinesOnHTTP2(t *testing.T) {
	a, _, _, _, _, _ := attachPair(t)
	x, _ := a.s.Node.Get("attic")
	c, _ := a.s.Node.Client(x)
	tr := c.Transport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = false
	tr.TLSClientConfig.NextProtos = []string{"http/1.1"}
	c.Transport = tr
	t.Cleanup(tr.CloseIdleConnections)
	resp, err := c.Post("https://"+x.Address+"/node/v1/attach?agent=k3f9a2&mode=view", "application/octet-stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusHTTPVersionNotSupported {
		t.Fatalf("HTTP/1.1: %d", resp.StatusCode)
	}
	// Every other node route still takes HTTP/1.1, and the link's own
	// client speaks it (a dead connection is given up with its call).
	c2, _ := a.s.Node.Client(x)
	t.Cleanup(c2.Transport.(*http.Transport).CloseIdleConnections)
	for _, c := range []*http.Client{c, c2} {
		resp, err = c.Get("https://" + x.Address + "/node/v1/hello")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ProtoMajor != 1 {
			t.Errorf("hello: %d on %s", resp.StatusCode, resp.Proto)
		}
	}
}

// Two typing viewers: the window goes back to tmux's sizing only when the
// last one leaves; and a deck that starts gives every window back.
func TestAttachWindowGoesBackWithTheLastTypist(t *testing.T) {
	_, _, _, _, pane, local := attachPair(t)
	pane.mu.Lock()
	back := pane.back
	pane.mu.Unlock()
	if back == 0 {
		t.Errorf("windows not given back when the deck started")
	}
	v1, code, msg := open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v1 == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v2, code, msg := open(t, local, "k3f9a2@a", rule.Type, 100, 30)
	if v2 == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v1.send(attach.SizeFrame(90, 20))
	v2.send(attach.SizeFrame(70, 20))
	waitFor(t, "both resized", 3*time.Second, func() bool { _, r := pane.seen(); return len(r) >= 2 })
	v1.send(attach.Frame{Kind: attach.Detach})
	v1.end()
	time.Sleep(200 * time.Millisecond)
	if _, r := pane.seen(); r[len(r)-1] == [2]int{0, 0} {
		t.Errorf("given back while a typist stays: %v", r)
	}
	v2.send(attach.Frame{Kind: attach.Detach})
	v2.end()
	waitFor(t, "given back", 3*time.Second, func() bool { _, r := pane.seen(); return r[len(r)-1] == [2]int{0, 0} })
}
