package server

import (
	"context"
	"fmt"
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
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
)

// The commands and queries on the bus: the body each route needs, and the
// answer the test server gives (no hats book, pets off, the trick off, a
// controller that can't add sessions, restore, hand over or send prompts, no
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
	"POST /v1/agents/{id}/move":               {`{"slot": 3}`, 204},
	"POST /v1/agents/{id}/attention":          {`{"slot": 2}`, 409}, // a1 doesn't need you
	"POST /v1/order":                          {`{"ids": ["a1"]}`, 204},
	"GET /v1/hats":                            {"", 200},
	"GET /v1/machines":                        {"", 200},
	"POST /v1/hats":                           {`{"folder": "/work/docs", "shape": "cap"}`, 501},
	"POST /v1/agents/{id}/hat":                {`{"shape": "cap"}`, 400}, // a1 has no folder
	"POST /v1/agents/{id}/pet/hatch":          {"", 409},
	"POST /v1/stash":                          {`{"ids": []}`, 204},
	"POST /v1/magic/view":                     {`{"ids": []}`, 204},
	"GET /v1/live":                            {"", 200},
	"POST /v1/live/{session}/add":             {"", 501},
	"POST /v1/restore":                        {"", 501},
	"POST /v1/agents":                         {`{"folder": "/work/new"}`, 501}, // the test server's controller can't start agents
	"POST /v1/agents/{id}/handoff":            {`{"account": "work"}`, 501},
	"POST /v1/agents/{id}/prompt":             {`{"text": "fix the failing test"}`, 501},
	"GET /v1/agents/{id}/queue":               {"", 200},
	"GET /v1/agents/{id}/result":              {"", 501}, // the test server reads no folders
	"GET /v1/agents/{id}/result/diff":         {"", 501},
	"GET /v1/agents/{id}/result/file":         {"", 400}, // no path
	"GET /v1/state":                           {"", 200},
	"POST /v1/agents/{id}/queue/{qid}/cancel": {"", 404},
	"GET /v1/links":                           {"", 200},
	"GET /v1/map":                             {"", 200},
	"PUT /v1/map/positions":                   {`{"zoom": 1}`, 501}, // the test server keeps no positions
	"PUT /v1/links/{a}/{b}":                   {"", 404},            // the test server keeps no links
	"DELETE /v1/links/{a}/{b}":                {"", 404},
	"PUT /v1/agents/{id}/rank":                {`{"rank": 60}`, 204},
	"PUT /v1/agents/{id}/project":             {`{"project": null}`, 204},
}

// noRoute is each query on the bus with no route of its own, and the routes
// it reads: it needs what they need.
var noRoute = map[string][]string{
	"MCP get_hierarchy": {"GET /v1/state", "GET /v1/links"},
	"MCP get_agent":     {"GET /v1/state"},
}

// routePath is the path of route pattern, with made-up ids.
func routePath(pattern string) string {
	return strings.NewReplacer("{id}", "a1", "{session}", "s1", "{qid}", "q1", "{a}", "a1", "{b}", "b2").Replace(pattern)
}

// The commands on the bus that only MCP sends: no route, so their name is
// the tool's audit action ("mcp restart_agent"), and the tool that sends
// them, with arguments that get past the tool's own reading. start_agent
// sends POST /v1/agents's command.
var toolCommands = map[string]struct {
	tool string
	args mcpArgs
}{
	"mcp restart_agent":       {"restart_agent", mcpArgs{"agent_id": "a1"}},
	"mcp restart_idle_agents": {"restart_idle_agents", mcpArgs{}},
	"mcp create_project":      {"create_project", mcpArgs{"name": "garden", "folders": []any{"/work/garden"}}},
	"mcp update_project":      {"update_project", mcpArgs{"project": "docs", "name": "handbook"}},
	"mcp remove_project":      {"remove_project", mcpArgs{"project": "docs"}},
}

// nodeCommands are on the bus for calls only another machine sends (a
// handover): no listener has a route for them (TestHandoverStaysDirect,
// TestNodeCommandsHaveNoRoute).
var nodeCommands = map[string]bool{"node handover/plan": true, "node handover/export": true, "node handover/read": true, "node handover/done": true}

// No listener takes a node command's path: an admin device gets 400 or
// 404, never the command.
func TestNodeCommandsHaveNoRoute(t *testing.T) {
	s, _ := newTestServer()
	boss, _ := s.Devices.Get("boss")
	for name := range nodeCommands {
		path := "/v1/agents/a1/" + strings.TrimPrefix(name, "node ")
		if code, out := asDevice(s, boss, "POST", path, []byte(`{}`)); code < 400 || code >= 500 {
			t.Errorf("%s as an admin device: %d %s", path, code, out)
		}
	}
}

// routeNeeds is the scope each route's command or query needs: reading is
// view; acting on an agent or on the deck's layout is act; stopping,
// restarting, adding or handing over agents, and changing links, ranks and
// projects, is admin. The network listener, Deck Link and MCP read it from
// the bus (Server.Need), so this table is the API's scopes.
var routeNeeds = map[string]access.Scope{
	"DELETE /v1/links/{a}/{b}":                access.Admin,
	"GET /v1/agents/{id}/queue":               access.View,
	"GET /v1/agents/{id}/result":              access.View,
	"GET /v1/agents/{id}/result/diff":         access.Act,
	"GET /v1/agents/{id}/result/file":         access.Act,
	"GET /v1/hats":                            access.View,
	"GET /v1/links":                           access.View,
	"GET /v1/live":                            access.Admin,
	"GET /v1/machines":                        access.View,
	"GET /v1/map":                             access.View,
	"GET /v1/state":                           access.View,
	"POST /v1/agents/{id}/answer":             access.Act,
	"POST /v1/agents/{id}/attention":          access.Act,
	"POST /v1/agents/{id}/dismiss":            access.Admin,
	"POST /v1/agents/{id}/focus":              access.Act,
	"POST /v1/agents/{id}/handoff":            access.Admin,
	"POST /v1/agents/{id}/hat":                access.Act,
	"POST /v1/agents/{id}/interrupt":          access.Act,
	"POST /v1/agents/{id}/move":               access.Act,
	"POST /v1/agents/{id}/pet/hatch":          access.Act,
	"POST /v1/agents/{id}/prompt":             access.Act,
	"POST /v1/agents/{id}/queue/{qid}/cancel": access.Act,
	"POST /v1/agents/{id}/resume":             access.Admin,
	"POST /v1/hats":                           access.Act,
	"POST /v1/live/{session}/add":             access.Admin,
	"POST /v1/magic/view":                     access.Act,
	"POST /v1/order":                          access.Act,
	"POST /v1/restore":                        access.Admin,
	"POST /v1/agents":                         access.Admin,
	"POST /v1/stash":                          access.Act,
	"PUT /v1/agents/{id}/project":             access.Admin,
	"PUT /v1/agents/{id}/rank":                access.Admin,
	"PUT /v1/links/{a}/{b}":                   access.Admin,
	"PUT /v1/map/positions":                   access.Act,
}

// Every command and query on the bus is in the lists above, needs the scope
// routeNeeds gives its route, and has its route: a caller with admin gets
// the bus's answer. Server.Need gives every route that same scope.
func TestCommandsMatchTheirRoutes(t *testing.T) {
	s, _ := newTestServer()
	boss, _ := s.Devices.Get("boss")
	var names []string
	for _, m := range s.Commands().Messages() {
		if reads, ok := noRoute[m.Name()]; ok {
			need := access.View
			for _, r := range reads {
				method, pattern, _ := strings.Cut(r, " ")
				if n := s.Need(method, routePath(pattern)); !need.Allows(n) {
					need = n
				}
			}
			if m.Need() != need {
				t.Errorf("%s needs %s on the bus and %s on the routes it reads", m.Name(), m.Need(), need)
			}
			continue
		}
		names = append(names, m.Name())
		if _, ok := toolCommands[m.Name()]; ok || nodeCommands[m.Name()] {
			continue
		}
		if _, ok := socketCommands[m.Name()]; ok {
			continue // the unix socket's own: TestSocketCommands
		}
		method, pattern, _ := strings.Cut(m.Name(), " ")
		path := routePath(pattern)
		want, ok := routeNeeds[m.Name()]
		if !ok {
			t.Errorf("%s has no row in routeNeeds", m.Name())
		}
		if m.Need() != want {
			t.Errorf("%s needs %s on the bus, routeNeeds says %s", m.Name(), m.Need(), want)
		}
		if got := s.Need(method, path); got != want {
			t.Errorf("%s: Need says %s on its route, routeNeeds says %s", m.Name(), got, want)
		}
		if code, out := asDevice(s, boss, method, path, []byte(commandBodies[m.Name()].body)); code != commandBodies[m.Name()].code {
			t.Errorf("%s: %d %s", m.Name(), code, out)
		}
	}
	// Each route reaches the bus: with a bus that has no handlers, every
	// route fails, where a route that skipped the bus would still answer.
	bare, _ := newTestServer()
	bare.busOnce.Do(func() { bare.bus = bus.New(nil, nil, nil) })
	for _, m := range s.Commands().Messages() {
		if _, ok := toolCommands[m.Name()]; ok || nodeCommands[m.Name()] {
			continue
		}
		if _, ok := noRoute[m.Name()]; ok {
			continue
		}
		if _, ok := socketCommands[m.Name()]; ok {
			continue
		}
		method, pattern, _ := strings.Cut(m.Name(), " ")
		path := routePath(pattern)
		if code, out := asDevice(bare, boss, method, path, []byte(commandBodies[m.Name()].body)); code != http.StatusInternalServerError || !strings.Contains(string(out), "no handler") {
			t.Errorf("%s doesn't go through the bus: %d %s", m.Name(), code, out)
		}
	}
	var want []string
	for n := range commandBodies {
		want = append(want, n)
	}
	for n := range toolCommands {
		want = append(want, n)
	}
	for n := range socketCommands {
		want = append(want, n)
	}
	for n := range nodeCommands {
		want = append(want, n)
	}
	if !sameSet(names, want) {
		t.Errorf("on the bus: %q", names)
	}
	for n := range routeNeeds {
		if _, ok := commandBodies[n]; !ok {
			t.Errorf("routeNeeds has %s, which no command or query on the bus routes", n)
		}
	}
}

// A route that needs admin refuses an act board on every spelling of its
// path: one letter percent-encoded is still the same route.
func TestCommandsRefuseAnEncodedPath(t *testing.T) {
	s, _ := newTestServer()
	panel, _ := s.Devices.Get("panel")
	n := 0
	for _, m := range s.Commands().Messages() {
		if _, ok := toolCommands[m.Name()]; ok || nodeCommands[m.Name()] || m.Need() != access.Admin {
			continue
		}
		if _, ok := socketCommands[m.Name()]; ok {
			continue // not on the network listener at all: TestSocketCommandsOnlyOnTheSocket
		}
		n++
		method, pattern, _ := strings.Cut(m.Name(), " ")
		path := routePath(pattern)
		i := strings.LastIndexAny(path, "abcdefghijklmnopqrstuvwxyz")
		encoded := fmt.Sprintf("%s%%%02X%s", path[:i], path[i], path[i+1:])
		body := commandBodies[m.Name()].body
		if code, out := asDevice(s, panel, method, encoded, []byte(body)); code != http.StatusForbidden {
			t.Errorf("%s %s as an act device: %d %s", method, encoded, code, out)
		}
		if w := do(s.DeviceHandler(), method, encoded, body, map[string]string{"Device": "panel"}); w.Code != http.StatusForbidden {
			t.Errorf("%s %s on the network listener as act: %d %s", method, encoded, w.Code, w.Body)
		}
	}
	if n == 0 {
		t.Fatal("no admin command on the bus")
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

// A message that writes its own audit action names no single agent: the
// agent it would wait for and the action it writes can't disagree.
func TestActedIsNeverAimed(t *testing.T) {
	s, _ := newTestServer()
	n := 0
	for _, m := range s.Commands().Messages() {
		if _, acted := m.(bus.Acted); !acted {
			continue
		}
		n++
		if _, aimed := m.(bus.Aimed); aimed {
			t.Errorf("%s is Acted and Aimed", m.Name())
		}
	}
	if n == 0 {
		t.Fatal("no Acted message on the bus")
	}
}

// A request no listener checked has no scope: the bus refuses every
// command on it.
func TestCommandsNeedACheckedCaller(t *testing.T) {
	s, _ := newTestServer()
	for _, m := range s.Commands().Messages() {
		if _, ok := toolCommands[m.Name()]; ok || nodeCommands[m.Name()] {
			continue // no route; TestToolCommands checks them
		}
		if _, ok := socketCommands[m.Name()]; ok {
			continue // the unix socket's caller: TestSocketCommandsRefuseTheNetwork
		}
		if _, ok := noRoute[m.Name()]; ok {
			continue
		}
		method, pattern, _ := strings.Cut(m.Name(), " ")
		path := routePath(pattern)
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

// A command another machine sent has no request to end its wait: for a
// held agent it is refused as busy after dispatchWait, audited, and never
// runs later. (A board's, an MCP token's and Telegram's do the same: their
// own tests pin them.)
func TestAnotherMachineGivesUpOnAHeldAgent(t *testing.T) {
	s, _ := newTestServer()
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "two", Status: model.Idle}})
	ctl := &lockingCtl{}
	s.Ctl = ctl
	defer func(d time.Duration) { dispatchWait = d }(dispatchWait)
	dispatchWait = 50 * time.Millisecond
	release := ctl.locks.Lock("k3f9a2")
	attic := devices.Device{Name: "attic", Scope: access.Act}
	call := machines.Call{Key: "c1", By: "panel@attic", Scope: "act", Method: "POST", Path: "/v1/agents/k3f9a2/interrupt"}
	type answer struct {
		code int
		out  []byte
	}
	got := make(chan answer, 1)
	go func() {
		code, out := s.runFromMachine(attic, call)
		got <- answer{code, out}
	}()
	select {
	case a := <-got:
		if a.code != http.StatusConflict || !strings.Contains(string(a.out), "busy") {
			t.Errorf("%d %s", a.code, a.out)
		}
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("a call from another machine waited with no end for a held agent")
	}
	release()
	time.Sleep(50 * time.Millisecond)
	if n := ctl.interrupts.Load(); n != 0 {
		t.Errorf("the interrupt ran %d times after it was refused", n)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if !strings.Contains(string(b), `"device":"attic","action":"POST /v1/agents/k3f9a2/interrupt","status":409`) {
		t.Errorf("audit: %s", b)
	}
	// Once the agent is free, the next one goes through.
	call.Key = "c2"
	if code, out := s.runFromMachine(attic, call); code != http.StatusNoContent || ctl.interrupts.Load() != 1 {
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
	if code, out := asDevice(s, panel, "POST", "/v1/agents/a1/focus", nil); code != http.StatusNoContent {
		t.Errorf("focus as a device: %d %s", code, out)
	}
}

// Each listener builds its caller, never from a name: this computer and
// the dashboard hold admin on the local surface; a device or an MCP token
// holds its own scope on the network one.
func TestListenerCallers(t *testing.T) {
	for _, c := range []struct {
		got, want access.Caller
	}{
		{httpserver.LocalCaller, access.Caller{Kind: access.KindLocal, Scope: access.Admin, Via: access.Local}},
		{httpserver.WebCaller, access.Caller{Kind: access.KindWeb, Scope: access.Admin, Via: access.Local}},
		{deviceCaller(devices.Device{Name: "panel", Scope: access.Act}),
			access.Caller{Kind: access.KindDevice, Name: "panel", Scope: access.Act, Via: access.Network}},
		// A device named like this computer is still a device.
		{deviceCaller(devices.Device{Name: "local", Scope: access.View}),
			access.Caller{Kind: access.KindDevice, Name: "local", Scope: access.View, Via: access.Network}},
		{deviceCaller(devices.Device{Name: "mcp:ci/a1", Scope: access.Admin, As: access.Token("ci", "a1")}),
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
	s.Traffic = traffic.New(time.Now)
	by := deviceCaller(devices.Device{Name: "panel", Scope: access.Act})
	if _, err := bus.Send[agentinterrupt.AgentInterruptCommand, agentsvc.Done](context.Background(), s.Commands(),
		agentinterrupt.AgentInterruptCommand{AgentID: "a1", Caller: by}); err != nil {
		t.Fatal(err)
	}
	panel, _ := s.Devices.Get("panel")
	if code, out := asDevice(s, panel, "POST", "/v1/agents/a1/interrupt", nil); code != http.StatusNoContent {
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
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "q.json"), filestore.JSON{})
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

// A prompt another machine sent for a held agent is refused as busy after
// dispatchWait, audited, and never typed in later.
func TestAnotherMachineGivesUpOnAPromptForAHeldAgent(t *testing.T) {
	s, _ := newTestServer()
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "two", Status: model.Idle}})
	ctl := &promptingCtl{}
	s.Ctl = ctl
	defer func(d time.Duration) { dispatchWait = d }(dispatchWait)
	dispatchWait = 50 * time.Millisecond
	release := ctl.locks.Lock("k3f9a2")
	attic := devices.Device{Name: "attic", Scope: access.Act}
	got := make(chan int, 1)
	go func() {
		code, _ := s.runFromMachine(attic, machines.Call{Key: "c1", By: "panel@attic", Scope: "act", Method: "POST",
			Path: "/v1/agents/k3f9a2/prompt", Body: []byte(`{"text": "fix the failing test"}`)})
		got <- code
	}()
	select {
	case code := <-got:
		if code != http.StatusConflict {
			t.Errorf("%d", code)
		}
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("a call from another machine waited with no end for a held agent")
	}
	release()
	time.Sleep(50 * time.Millisecond)
	if typed := ctl.got(); len(typed) != 0 {
		t.Errorf("typed after it was refused: %q", typed)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if !strings.Contains(string(b), `"device":"attic","action":"POST /v1/agents/k3f9a2/prompt","status":409`) {
		t.Errorf("audit: %s", b)
	}
}
