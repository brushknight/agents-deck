package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// The commands and queries on the bus: the body each route needs, and the
// answer the test server gives (a controller that can't send prompts, no
// queue).
var commandBodies = map[string]struct {
	body string
	code int
}{
	"POST /v1/agents/{id}/answer":             {`{"promptId": "p1", "key": "1"}`, 204},
	"POST /v1/agents/{id}/interrupt":          {"", 204},
	"POST /v1/agents/{id}/focus":              {"", 204},
	"POST /v1/agents/{id}/dismiss":            {"", 204},
	"POST /v1/agents/{id}/resume":             {"", 204},
	"POST /v1/agents/{id}/prompt":             {`{"text": "fix the failing test"}`, 501},
	"GET /v1/agents/{id}/queue":               {"", 200},
	"POST /v1/agents/{id}/queue/{qid}/cancel": {"", 404},
}

// Every command and query on the bus is in the list above, needs what its
// route needs on the network listener (NeedScope), and has its route: a
// caller with admin gets the bus's answer.
func TestCommandsMatchTheirRoutes(t *testing.T) {
	s, _ := newTestServer()
	boss, _ := s.Devices.Get("boss")
	var names []string
	for _, m := range s.commands().Messages() {
		names = append(names, m.Name())
		method, pattern, _ := strings.Cut(m.Name(), " ")
		path := strings.NewReplacer("{id}", "a1", "{qid}", "q1").Replace(pattern)
		if need := NeedScope(method, path); m.Need() != need {
			t.Errorf("%s needs %s on the bus and %s on its route", m.Name(), m.Need(), need)
		}
		if code, out := s.Dispatch(boss, method, path, []byte(commandBodies[m.Name()].body)); code != commandBodies[m.Name()].code {
			t.Errorf("%s: %d %s", m.Name(), code, out)
		}
	}
	var want []string
	for n := range commandBodies {
		want = append(want, n)
	}
	if !sameSet(names, want) {
		t.Errorf("on the bus: %q", names)
	}
}

func sameSet(a, b []string) bool {
	m := map[string]int{}
	for _, x := range a {
		m[x]++
	}
	for _, x := range b {
		m[x]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return len(a) == len(b)
}

// A request no listener checked has no scope: the bus refuses every
// command on it.
func TestCommandsNeedACheckedCaller(t *testing.T) {
	s, _ := newTestServer()
	for _, m := range s.commands().Messages() {
		method, pattern, _ := strings.Cut(m.Name(), " ")
		path := strings.NewReplacer("{id}", "a1", "{qid}", "q1").Replace(pattern)
		if w := do(s.api(), method, path, commandBodies[m.Name()].body, nil); w.Code != http.StatusForbidden {
			t.Errorf("%s with no caller: %d %s", m.Name(), w.Code, w.Body)
		}
	}
}

// lockingCtl is a controller with its own agent locks, as the daemon has.
type lockingCtl struct {
	fakeCtl
	locks      agentlock.Locks
	interrupts atomic.Int32
}

func (c *lockingCtl) Locks() *agentlock.Locks { return &c.locks }
func (c *lockingCtl) Interrupt(string) error  { c.interrupts.Add(1); return nil }

// The server's bus waits on the controller's locks: an interrupt for an
// agent a prompt or a restart holds doesn't go through.
func TestCommandsShareTheControllersLocks(t *testing.T) {
	s, _ := newTestServer()
	ctl := &lockingCtl{}
	s.Ctl = ctl
	release := ctl.locks.Lock("a1")
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	w := do(withContext{s.UnixHandler(nil), ctx}, "POST", "/v1/agents/a1/interrupt", "", nil)
	if w.Code == http.StatusNoContent || ctl.interrupts.Load() != 0 {
		t.Fatalf("interrupted a held agent: %d %s", w.Code, w.Body)
	}
	if w.Code != http.StatusConflict {
		t.Errorf("a wait that gave up: %d %s", w.Code, w.Body)
	}
}

type withContext struct {
	h   http.Handler
	ctx context.Context
}

func (c withContext) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.h.ServeHTTP(w, r.WithContext(c.ctx))
}

// A command through Dispatch (a board, Telegram, another machine, MCP) has
// no request to end its wait: for a held agent it is refused as busy after
// dispatchWait, audited, and never runs later.
func TestDispatchGivesUpOnAHeldAgent(t *testing.T) {
	s, _ := newTestServer()
	ctl := &lockingCtl{}
	s.Ctl = ctl
	defer func(d time.Duration) { dispatchWait = d }(dispatchWait)
	dispatchWait = 50 * time.Millisecond
	release := ctl.locks.Lock("a1")
	panel, _ := s.Devices.Get("panel")
	type answer struct {
		code int
		out  []byte
	}
	got := make(chan answer, 1)
	go func() {
		code, out := s.Dispatch(panel, "POST", "/v1/agents/a1/interrupt", nil)
		got <- answer{code, out}
	}()
	select {
	case a := <-got:
		if a.code != http.StatusConflict || !strings.Contains(string(a.out), "busy") {
			t.Errorf("%d %s", a.code, a.out)
		}
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("Dispatch waited with no end for a held agent")
	}
	release()
	time.Sleep(50 * time.Millisecond)
	if n := ctl.interrupts.Load(); n != 0 {
		t.Errorf("the interrupt ran %d times after it was refused", n)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if !strings.Contains(string(b), `"device":"panel","action":"POST /v1/agents/a1/interrupt","status":409`) {
		t.Errorf("audit: %s", b)
	}
	// Once the agent is free, the next one goes through.
	if code, out := s.Dispatch(panel, "POST", "/v1/agents/a1/interrupt", nil); code != http.StatusNoContent || ctl.interrupts.Load() != 1 {
		t.Errorf("%d %s", code, out)
	}
}

// Focus only raises the agent's window: it answers at once while another
// action holds the agent.
func TestFocusDoesntWaitForTheLock(t *testing.T) {
	s, _ := newTestServer()
	ctl := &lockingCtl{}
	s.Ctl = ctl
	release := ctl.locks.Lock("a1")
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if w := do(withContext{s.UnixHandler(nil), ctx}, "POST", "/v1/agents/a1/focus", "", nil); w.Code != http.StatusNoContent {
		t.Errorf("focus on the unix socket: %d %s", w.Code, w.Body)
	}
	panel, _ := s.Devices.Get("panel")
	if code, out := s.Dispatch(panel, "POST", "/v1/agents/a1/focus", nil); code != http.StatusNoContent {
		t.Errorf("focus through Dispatch: %d %s", code, out)
	}
}

// Each listener builds its caller, never from a name: this computer and
// the dashboard hold admin on the local surface; a device or an MCP token
// holds its own scope on the network one.
func TestListenerCallers(t *testing.T) {
	for _, c := range []struct {
		got, want access.Caller
	}{
		{localCaller, access.Caller{Kind: access.KindLocal, Scope: access.Admin, Via: access.Local}},
		{webCaller, access.Caller{Kind: access.KindWeb, Scope: access.Admin, Via: access.Local}},
		{deviceCaller(devices.Device{Name: "panel", Scope: devices.Act}),
			access.Caller{Kind: access.KindDevice, Name: "panel", Scope: access.Act, Via: access.Network}},
		// A device named like this computer is still a device.
		{deviceCaller(devices.Device{Name: "local", Scope: devices.View}),
			access.Caller{Kind: access.KindDevice, Name: "local", Scope: access.View, Via: access.Network}},
		{deviceCaller(devices.Device{Name: "mcp:ci/a1", Scope: devices.Admin, As: access.Token("ci", "a1")}),
			access.Caller{Kind: access.KindToken, Name: "ci", Agent: "a1", Scope: access.Admin, Via: access.Network}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%+v, want %+v", c.got, c.want)
		}
	}
}

// A command that didn't come through the HTTP API gets its audit line and
// traffic from the bus, in the same form; one that did gets them once.
func TestCommandsAuditedOnce(t *testing.T) {
	s, _ := newTestServer()
	s.Traffic = traffic.New()
	by := deviceCaller(devices.Device{Name: "panel", Scope: devices.Act})
	if _, err := bus.Send[agentinterrupt.AgentInterruptCommand, agentsvc.Done](context.Background(), s.commands(),
		agentinterrupt.AgentInterruptCommand{AgentID: "a1", Caller: by}); err != nil {
		t.Fatal(err)
	}
	panel, _ := s.Devices.Get("panel")
	if code, out := s.Dispatch(panel, "POST", "/v1/agents/a1/interrupt", nil); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, out)
	}
	b, err := os.ReadFile(s.Audit.Path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d lines: %s", len(lines), b)
	}
	for _, l := range lines {
		if !strings.Contains(l, `"device":"panel","action":"POST /v1/agents/a1/interrupt","status":204`) {
			t.Errorf("audit line %s", l)
		}
	}
	if p := s.Traffic.Pairs(); len(p) != 1 || p[0].From != "panel" || p[0].To != "a1" || p[0].Count1h != 2 {
		t.Errorf("traffic %+v", p)
	}
}

// promptingCtl is lockingCtl that types prompts, as the daemon does: Prompt
// takes the agent's lock itself, PromptHeld leaves it to the caller.
type promptingCtl struct {
	lockingCtl
	mu    sync.Mutex
	typed []string
}

func (c *promptingCtl) Prompt(id, text string, interrupt bool) error {
	unlock := c.locks.Lock(id)
	defer unlock()
	return c.record("Prompt " + text)
}
func (c *promptingCtl) PromptHeld(id, text string, interrupt bool) error {
	if !c.held(id) {
		return c.record("PromptHeld without the lock " + text)
	}
	if interrupt {
		return c.record("PromptHeld interrupt " + text)
	}
	return c.record("PromptHeld " + text)
}

// held says whether someone holds id's lock now (it tries for 1 ms).
func (c *promptingCtl) held(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	unlock, err := c.locks.LockContext(ctx, id)
	if err != nil {
		return true
	}
	unlock()
	return false
}
func (c *promptingCtl) Type(id, text string) error {
	unlock := c.locks.Lock(id)
	defer unlock()
	return c.record("Type " + text)
}
func (c *promptingCtl) TypeHeld(id, text string) error {
	if !c.held(id) {
		return c.record("TypeHeld without the lock " + text)
	}
	return c.record("TypeHeld " + text)
}
func (c *promptingCtl) record(s string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.typed = append(c.typed, s)
	return nil
}
func (c *promptingCtl) got() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.typed...)
}

// A prompt takes the agent's lock on the bus, shared with the controller:
// it waits for a held agent (and gives up when the request ends), then
// types in with the lock already held: now, after an interrupt, typed
// ahead, and in queue mode when it goes in at once.
func TestPromptsTakeTheSharedLock(t *testing.T) {
	s, _ := newTestServer()
	ctl := &promptingCtl{}
	s.Ctl = ctl
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "q.json"))
	release := ctl.locks.Lock("a1")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	w := do(withContext{s.UnixHandler(nil), ctx}, "POST", "/v1/agents/a1/prompt", `{"text": "fix the failing test"}`, nil)
	if w.Code != http.StatusConflict || len(ctl.got()) != 0 {
		t.Fatalf("a prompt for a held agent: %d %s, typed %q", w.Code, w.Body, ctl.got())
	}
	release()
	for _, c := range []struct{ body, want string }{
		{`{"text": "fix the failing test"}`, "204"},
		{`{"text": "stop and fix it", "mode": "interrupt"}`, "204"},
		{`{"text": "and the docs", "mode": "type"}`, "204"},
		{`{"text": "then the changelog", "mode": "queue"}`, "200"},
	} {
		if w := within(t, s.UnixHandler(nil), "POST", "/v1/agents/a1/prompt", c.body); strconv.Itoa(w.Code) != c.want {
			t.Fatalf("%s: %d %s", c.body, w.Code, w.Body)
		}
	}
	want := []string{"PromptHeld fix the failing test", "PromptHeld interrupt stop and fix it", "TypeHeld and the docs", "PromptHeld then the changelog"}
	if got := ctl.got(); !reflect.DeepEqual(got, want) {
		t.Errorf("typed %q", got)
	}
}

// within runs one request, failing the test if it hangs (a lock taken twice).
func within(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() { got <- do(h, method, path, body, nil) }()
	select {
	case w := <-got:
		return w
	case <-time.After(5 * time.Second):
		t.Fatalf("%s %s %s hung: a lock taken twice?", method, path, body)
		return nil
	}
}

// A prompt through Dispatch (a board, Telegram, another machine, MCP) for a
// held agent is refused as busy after dispatchWait, audited, and never
// typed in later.
func TestDispatchGivesUpOnAPromptForAHeldAgent(t *testing.T) {
	s, _ := newTestServer()
	ctl := &promptingCtl{}
	s.Ctl = ctl
	defer func(d time.Duration) { dispatchWait = d }(dispatchWait)
	dispatchWait = 50 * time.Millisecond
	release := ctl.locks.Lock("a1")
	panel, _ := s.Devices.Get("panel")
	got := make(chan int, 1)
	go func() {
		code, _ := s.Dispatch(panel, "POST", "/v1/agents/a1/prompt", []byte(`{"text": "fix the failing test"}`))
		got <- code
	}()
	select {
	case code := <-got:
		if code != http.StatusConflict {
			t.Errorf("%d", code)
		}
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("Dispatch waited with no end for a held agent")
	}
	release()
	time.Sleep(50 * time.Millisecond)
	if typed := ctl.got(); len(typed) != 0 {
		t.Errorf("typed after it was refused: %q", typed)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if !strings.Contains(string(b), `"device":"panel","action":"POST /v1/agents/a1/prompt","status":409`) {
		t.Errorf("audit: %s", b)
	}
}
