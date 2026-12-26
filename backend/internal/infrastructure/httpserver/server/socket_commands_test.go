package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionevent"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// socketCommands are the commands only the unix socket sends, each with a
// path and a body its route takes: a hook's event (agentctl hook) and a
// start from the CLI (agentctl new, agentctl sim).
var socketCommands = map[string]struct{ path, body string }{
	"POST /hook":         {"/hook?agent=a1", `{"hook_event_name": "Stop"}`},
	"POST /local/agents": {"/local/agents", `{"dir": "/work/new"}`},
}

// recLocal is the unix socket's controller: it notes each hook and each
// start, in the order they came, and fails them with err.
type recLocal struct {
	*fakeCtl
	mu     sync.Mutex
	hooks  []string // "<agent> <body>"
	starts []controller.CreateOpts
	err    error
	panics bool // the controller panics in a hook and a start
}

func (l *recLocal) Hook(agent string, body []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hooks = append(l.hooks, agent+" "+string(body))
	if l.panics {
		panic("made-up controller failure")
	}
	return l.err
}

func (l *recLocal) Create(o controller.CreateOpts) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.starts = append(l.starts, o)
	if l.panics {
		panic("made-up controller failure")
	}
	if l.err != nil {
		return "", l.err
	}
	return "n3w0n3", nil
}

func (l *recLocal) ResumeSession(string, string, string) (string, error) { return "", nil }
func (l *recLocal) HistoryJSON() any                                     { return []any{} }

func (l *recLocal) seen() (hooks []string, starts []controller.CreateOpts) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.hooks...), append([]controller.CreateOpts(nil), l.starts...)
}

// socketDeck is a test server whose unix socket goes to a recLocal, and the
// traffic it records.
func socketDeck(t *testing.T) (*Server, *recLocal, http.Handler, func() []traffic.Event) {
	t.Helper()
	s, ctl := newTestServer()
	s.Traffic = traffic.New(time.Now)
	var mu sync.Mutex
	var seen []traffic.Event
	s.Traffic.OnAdd(func(e traffic.Event) { mu.Lock(); seen = append(seen, e); mu.Unlock() })
	lc := &recLocal{fakeCtl: ctl}
	return s, lc, s.UnixHandler(lc), func() []traffic.Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]traffic.Event(nil), seen...)
	}
}

// Each command only the unix socket sends needs admin, works on this
// computer only, names no agent (so it never waits for one), and is the
// one way its route acts: with a bus that has no handlers, the route fails
// and the controller hears nothing.
func TestSocketCommands(t *testing.T) {
	s, _ := newTestServer()
	n := 0
	for _, m := range s.Commands().Messages() {
		if _, ok := socketCommands[m.Name()]; !ok {
			continue
		}
		n++
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s needs %s on %v", m.Name(), m.Need(), m.Surface())
		}
		if _, aimed := m.(bus.Aimed); aimed {
			t.Errorf("%s names an agent: it would wait for its lock", m.Name())
		}
		if _, acted := m.(bus.Acted); acted {
			t.Errorf("%s writes its own action", m.Name())
		}
	}
	if n != len(socketCommands) {
		t.Errorf("%d of %d socket commands on the bus", n, len(socketCommands))
	}
	bare, ctl := newTestServer()
	bare.busOnce.Do(func() { bare.bus = bus.New(nil, nil, nil) })
	lc := &recLocal{fakeCtl: ctl}
	h := bare.UnixHandler(lc)
	for name, c := range socketCommands {
		method, _, _ := strings.Cut(name, " ")
		if w := do(h, method, c.path, c.body, nil); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "no handler") {
			t.Errorf("%s doesn't go through the bus: %d %s", name, w.Code, w.Body)
		}
	}
	if hooks, starts := lc.seen(); len(hooks)+len(starts) != 0 {
		t.Errorf("reached past the bus: %q %+v", hooks, starts)
	}
}

// The bus refuses a hook or a start from anywhere but this computer, a
// caller with admin on the network side included, and from a caller on
// this computer without admin; each refusal has one line, and the
// controller hears nothing.
func TestSocketCommandsRefuseTheNetwork(t *testing.T) {
	s, lc, _, _ := socketDeck(t)
	boss := deviceCaller(devices.Device{Name: "boss", Scope: access.Admin})
	looker := access.Caller{Kind: access.KindLocal}.Holding(access.View, access.Local)
	for _, by := range []access.Caller{boss, looker} {
		if _, err := bus.Send[sessionevent.SessionEventCommand, agentsvc.Unaudited](context.Background(), s.Commands(),
			sessionevent.SessionEventCommand{AgentID: "a1", Body: []byte(`{}`), Caller: by}); !errors.Is(err, apperrors.ErrLocalOnly) && !errors.Is(err, apperrors.ErrForbidden) {
			t.Errorf("a hook from %s: %v", by, err)
		}
		if _, err := bus.Send[agentstart.LocalStartCommand, agentsvc.LocalStarted](context.Background(), s.Commands(),
			agentstart.LocalStartCommand{Opts: controller.CreateOpts{Dir: "/work/new"}, Caller: by}); !errors.Is(err, apperrors.ErrLocalOnly) && !errors.Is(err, apperrors.ErrForbidden) {
			t.Errorf("a start from %s: %v", by, err)
		}
	}
	if hooks, starts := lc.seen(); len(hooks)+len(starts) != 0 {
		t.Errorf("the controller heard %q %+v", hooks, starts)
	}
	if got := auditLines(t, s); len(got) != 4 {
		t.Errorf("audit: %+v, want one line per refusal", got)
	}
}

// Neither a hook nor a start from the CLI can be sent to the deck from
// the network listener (a device with admin) or the dashboard on loopback
// (signed in): only the unix socket has their routes.
func TestSocketCommandsOnlyOnTheSocket(t *testing.T) {
	s, lc, _, _ := socketDeck(t)
	session := map[string]string{"Cookie": httpserver.SessionCookie + "=" + s.WebSession, "Origin": "http://127.0.0.1:7340"}
	for name, c := range socketCommands {
		method, _, _ := strings.Cut(name, " ")
		for where, w := range map[string]int{
			"network listener": do(s.DeviceHandler(), method, c.path, c.body, map[string]string{"Device": "boss"}).Code,
			"dashboard":        do(s.LocalHandler(), method, c.path, c.body, session).Code,
		} {
			if w < 300 {
				t.Errorf("%s on the %s: %d", name, where, w)
			}
		}
	}
	if hooks, starts := lc.seen(); len(hooks)+len(starts) != 0 {
		t.Errorf("the controller heard %q %+v", hooks, starts)
	}
}

// A hook on the socket answers as it always has: 204 and nothing else; the
// payload reaches the controller as it came, cut at 1 MB, with the agent
// the hook named ("" for none); any error the controller gives is 400
// with its words (an agent it can't find too, never 404); and nothing is
// audited or recorded as traffic. Hooks reach the controller in the order
// they come.
func TestHookOnTheSocket(t *testing.T) {
	s, lc, h, seen := socketDeck(t)
	big := `{"hook_event_name": "PostToolUse", "tool_response": "` + strings.Repeat("x", 1<<20) + `"}`
	events := []struct{ path, body, want string }{
		{"/hook?agent=a1", `{"hook_event_name": "UserPromptSubmit", "prompt": "fix the failing test"}`, `a1 {"hook_event_name": "UserPromptSubmit", "prompt": "fix the failing test"}`},
		{"/hook?agent=a1", `{"hook_event_name": "PreToolUse"}`, `a1 {"hook_event_name": "PreToolUse"}`},
		{"/hook?agent=a1", `{"hook_event_name": "Notification", "message": "needs your permission"}`, `a1 {"hook_event_name": "Notification", "message": "needs your permission"}`},
		{"/hook?agent=a1", `{"hook_event_name": "Stop"}`, `a1 {"hook_event_name": "Stop"}`},
		{"/hook", `{"session_id": "0b7c1a52-1111-4222-8333-944455556666", "hook_event_name": "SessionStart"}`, ` {"session_id": "0b7c1a52-1111-4222-8333-944455556666", "hook_event_name": "SessionStart"}`},
		{"/hook?agent=a%2F1&agent=b2", `not json`, `a/1 not json`},
		{"/hook?agent=a1", ``, `a1 `},
		{"/hook?agent=a1", big, "a1 " + big[:1<<20]},
	}
	for _, e := range events {
		w := do(h, "POST", e.path, e.body, nil)
		if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
			t.Errorf("%s: %d %q", e.path, w.Code, w.Body)
		}
	}
	hooks, _ := lc.seen()
	if len(hooks) != len(events) {
		t.Fatalf("%d hooks reached the controller, want %d", len(hooks), len(events))
	}
	for i, e := range events {
		if hooks[i] != e.want {
			t.Errorf("hook %d reached the controller as %.80q, want %.80q", i, hooks[i], e.want)
		}
	}
	for _, err := range []error{errors.New("invalid character 'n' looking for beginning of value"), apperrors.ErrAgentNotFound,
		apperrors.With(apperrors.ErrInvalid, "made-up words")} {
		lc.err = err
		w := do(h, "POST", "/hook?agent=zzzzzz", `{"hook_event_name": "Stop"}`, nil)
		if w.Code != http.StatusBadRequest || w.Body.String() != `{"error":`+quote(err.Error())+"}\n" {
			t.Errorf("%v: %d %s", err, w.Code, w.Body)
		}
	}
	if b, _ := os.ReadFile(s.Audit.Path); len(b) != 0 {
		t.Errorf("a hook was audited: %s", b)
	}
	if got := seen(); len(got) != 0 {
		t.Errorf("a hook was recorded as traffic: %+v", got)
	}
}

// A hook is folded in the moment it comes, even while another action
// holds its agent (a prompt being typed): it never waits for the lock.
func TestHookDoesntWaitForTheAgent(t *testing.T) {
	s, ctl := newTestServer()
	locking := &lockingCtl{}
	s.Ctl = locking
	lc := &recLocal{fakeCtl: ctl}
	h := s.UnixHandler(lc)
	release := locking.locks.Lock("a1")
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if w := do(withContext{h, ctx}, "POST", "/hook?agent=a1", `{"hook_event_name": "Stop"}`, nil); w.Code != http.StatusNoContent {
		t.Errorf("a hook for a held agent: %d %s", w.Code, w.Body)
	}
	if hooks, _ := lc.seen(); len(hooks) != 1 {
		t.Errorf("hooks: %q", hooks)
	}
}

// A start from the CLI answers as it always has: 200 {"id"}, with every
// option the CLI gave reaching the controller; a body that isn't JSON is
// 400 "bad json" and starts nothing; any error the controller gives is
// 400 with its words. No line is audited; a start that went through is
// recorded once as traffic from this computer to the new agent.
func TestStartFromTheCLI(t *testing.T) {
	s, lc, h, seen := socketDeck(t)
	all := controller.CreateOpts{Dir: "/work/new", Title: "Release notes", Tool: "sim", Account: "work", Speed: 2.5, Patience: 7}
	// Every option the CLI has is set above: one added later must be set
	// here too, so the test sees it reach the controller.
	for i, v := 0, reflect.ValueOf(all); i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Fatalf("CreateOpts.%s isn't set in this test", v.Type().Field(i).Name)
		}
	}
	w := do(h, "POST", "/local/agents", `{"dir": "/work/new", "title": "Release notes", "tool": "sim", "account": "work", "speed": 2.5, "patience": 7}`, nil)
	if w.Code != http.StatusOK || w.Body.String() != "{\"id\":\"n3w0n3\"}\n" {
		t.Errorf("start: %d %s", w.Code, w.Body)
	}
	if _, starts := lc.seen(); len(starts) != 1 || !reflect.DeepEqual(starts[0], all) {
		t.Errorf("the controller was asked %+v", starts)
	}
	if got := seen(); len(got) != 1 || got[0].From != "local" || got[0].To != "n3w0n3" {
		t.Errorf("traffic: %+v", got)
	}
	for _, body := range []string{`nope`, ``, `{"dir": ` + strings.Repeat(" ", 8192) + `"/work/new"}`} {
		if w := do(h, "POST", "/local/agents", body, nil); w.Code != http.StatusBadRequest || w.Body.String() != "{\"error\":\"bad json\"}\n" {
			t.Errorf("%.20q: %d %s", body, w.Code, w.Body)
		}
	}
	if _, starts := lc.seen(); len(starts) != 1 {
		t.Errorf("a body that isn't JSON started an agent: %+v", starts)
	}
	for _, err := range []error{errors.New("not a directory: /work/none"), apperrors.With(apperrors.ErrUnavailable, "made-up words")} {
		lc.err = err
		if w := do(h, "POST", "/local/agents", `{"dir": "/work/none"}`, nil); w.Code != http.StatusBadRequest || w.Body.String() != `{"error":`+quote(err.Error())+"}\n" {
			t.Errorf("%v: %d %s", err, w.Code, w.Body)
		}
	}
	if b, _ := os.ReadFile(s.Audit.Path); len(b) != 0 {
		t.Errorf("a start from the CLI was audited: %s", b)
	}
	if got := seen(); len(got) != 1 {
		t.Errorf("a failed start was recorded as traffic: %+v", got)
	}
}

// A start body up to 8 KB is read whole: a long title just under the
// limit starts the agent with all of it.
func TestStartFromTheCLIReadsUpTo8KB(t *testing.T) {
	_, lc, h, _ := socketDeck(t)
	title := strings.Repeat("t", 8000)
	if w := do(h, "POST", "/local/agents", `{"dir": "/work/new", "title": "`+title+`"}`, nil); w.Code != http.StatusOK {
		t.Fatalf("a %d-byte body: %d %s", len(title)+40, w.Code, w.Body)
	}
	if _, starts := lc.seen(); len(starts) != 1 || starts[0].Title != title {
		t.Errorf("the controller was asked %d starts", len(starts))
	}
}

// A controller that panics in a hook or a start gets 500 "the action failed
// unexpectedly" and one audit line, under this computer, and the deck goes
// on.
func TestSocketControllerPanic(t *testing.T) {
	for name, c := range socketCommands {
		s, lc, h, _ := socketDeck(t)
		lc.panics = true
		method, _, _ := strings.Cut(name, " ")
		w := do(h, method, c.path, c.body, nil)
		if w.Code != http.StatusInternalServerError || w.Body.String() != "{\"error\":\"the action failed unexpectedly\"}\n" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		got := auditLines(t, s)
		if len(got) != 1 || got[0].Device != "local" || got[0].Action != name || got[0].Status != http.StatusInternalServerError {
			t.Errorf("%s: audit %+v", name, got)
		}
	}
}

// Each unix socket handler keeps its own controller: a second handler on
// the same server takes no hooks or starts from the first.
func TestEachSocketKeepsItsController(t *testing.T) {
	s, ctl := newTestServer()
	one, two := &recLocal{fakeCtl: ctl}, &recLocal{fakeCtl: ctl}
	h1 := s.UnixHandler(one)
	h2 := s.UnixHandler(two)
	do(h1, "POST", "/hook?agent=a1", `{"hook_event_name": "Stop"}`, nil)
	do(h1, "POST", "/local/agents", `{"dir": "/work/one"}`, nil)
	do(h2, "POST", "/hook?agent=a1", `{"hook_event_name": "UserPromptSubmit"}`, nil)
	h1hooks, h1starts := one.seen()
	h2hooks, h2starts := two.seen()
	if len(h1hooks) != 1 || len(h1starts) != 1 || h1starts[0].Dir != "/work/one" || len(h2hooks) != 1 || len(h2starts) != 0 ||
		!strings.Contains(h2hooks[0], "UserPromptSubmit") {
		t.Errorf("first socket %q %+v, second %q %+v", h1hooks, h1starts, h2hooks, h2starts)
	}
}

// quote is s as JSON writes it.
func quote(s string) string {
	_, b := httpapi.JSONBody(0, s)
	return strings.TrimSuffix(string(b), "\n")
}
