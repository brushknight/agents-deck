package server

import (
	"context"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// The commands and queries on the bus: the body each route needs, and the
// answer the test server gives (no hats book, pets off, the trick off, a
// controller that can't add sessions, restore or hand over).
var commandBodies = map[string]struct {
	body string
	code int
}{
	"POST /v1/agents/{id}/answer":    {`{"promptId": "p1", "key": "1"}`, 204},
	"POST /v1/agents/{id}/interrupt": {"", 204},
	"POST /v1/agents/{id}/focus":     {"", 204},
	"POST /v1/agents/{id}/dismiss":   {"", 204},
	"POST /v1/agents/{id}/resume":    {"", 204},
	"POST /v1/agents/{id}/move":      {`{"slot": 3}`, 204},
	"POST /v1/agents/{id}/attention": {`{"slot": 2}`, 409}, // a1 doesn't need you
	"POST /v1/order":                 {`{"ids": ["a1"]}`, 204},
	"GET /v1/hats":                   {"", 200},
	"POST /v1/hats":                  {`{"folder": "/work/docs", "shape": "cap"}`, 501},
	"POST /v1/agents/{id}/hat":       {`{"shape": "cap"}`, 400}, // a1 has no folder
	"POST /v1/agents/{id}/pet/hatch": {"", 409},
	"POST /v1/stash":                 {`{"ids": []}`, 204},
	"POST /v1/magic/view":            {`{"ids": []}`, 204},
	"GET /v1/live":                   {"", 200},
	"POST /v1/live/{session}/add":    {"", 501},
	"POST /v1/restore":               {"", 501},
	"POST /v1/agents/{id}/handoff":   {`{"account": "work"}`, 501},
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
		path := strings.NewReplacer("{id}", "a1", "{session}", "s1").Replace(pattern)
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

// A request no listener checked has no scope: the bus refuses its command.
func TestCommandsNeedACheckedCaller(t *testing.T) {
	s, _ := newTestServer()
	w := do(s.api(), "POST", "/v1/agents/a1/interrupt", "", nil)
	if w.Code != http.StatusForbidden {
		t.Errorf("%d %s", w.Code, w.Body)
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
