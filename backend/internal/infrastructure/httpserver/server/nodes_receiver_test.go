package server

// The receiving side of a call another machine sent, attacked from the side:
// every scope a sender can name, odd methods and paths, forged callers,
// replayed keys; then a machine cut off mid-batch, and what the route runs.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// rcvAct posts a raw body to attic's /node/v1/act as studio.
func rcvAct(t *testing.T, b *deck, raw string) (int, node.Answer) {
	t.Helper()
	from, ok := b.s.Devices.Get("studio")
	if !ok {
		t.Fatal("no studio device on attic")
	}
	w := httptest.NewRecorder()
	b.s.Node.ServeAct(w, httptest.NewRequest("POST", "/node/v1/act", strings.NewReader(raw)), from)
	var a node.Answer
	_ = json.Unmarshal(w.Body.Bytes(), &a)
	return w.Code, a
}

func rcvOutbox(t *testing.T, b *deck, calls ...node.Call) []node.Answer {
	t.Helper()
	from, _ := b.s.Devices.Get("studio")
	raw, _ := json.Marshal(map[string]any{"calls": calls})
	w := httptest.NewRecorder()
	b.s.Node.ServeOutbox(w, httptest.NewRequest("POST", "/node/v1/outbox", bytes.NewReader(raw)), from)
	var out struct{ Answers []node.Answer }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out.Answers
}

var rcvKeyN int
var rcvKeyMu sync.Mutex

func rcvKey() string {
	rcvKeyMu.Lock()
	defer rcvKeyMu.Unlock()
	rcvKeyN++
	return "rk" + strings.Repeat("0", 6) + itoa(rcvKeyN)
}

// Every machine scope x every scope a sender can name: the call holds
// min(named or act, machine), a scope that isn't one runs nothing, and
// each refusal has one line on attic. zzzzzz isn't an agent: admitted is
// 404, refused 403, bad 400.
func TestReceiverScopeMatrix(t *testing.T) {
	a, b, _, _, ctl := actPair(t)
	_ = a
	rank := map[string]int{"view": 0, "act": 1, "admin": 2}
	calls := []struct{ method, path, need string }{
		{"GET", "/v1/agents/zzzzzz/queue", "view"},
		{"POST", "/v1/agents/zzzzzz/interrupt", "act"},
		{"POST", "/v1/agents/zzzzzz/dismiss", "admin"},
		{"PUT", "/v1/agents/zzzzzz/rank", "admin"},
	}
	sent := []string{"", "view", "act", "admin", "ADMIN", "Admin", " admin", "admin ", "admin\x00", "root", "admin,act", "*", "null"}
	for _, ms := range []devices.Scope{devices.View, devices.Act, devices.Admin} {
		if err := b.s.Devices.SetScope("studio", ms); err != nil {
			t.Fatal(err)
		}
		for _, sc := range sent {
			for _, c := range calls {
				before := len(auditLines(t, b.s))
				body := map[string]any{"key": rcvKey(), "by": "mcp:x@studio", "method": c.method, "path": c.path, "body": map[string]int{"rank": 5}}
				if sc != "null" {
					body["scope"] = sc
				} else {
					body["scope"] = nil
				}
				raw, _ := json.Marshal(body)
				code, ans := rcvAct(t, b, string(raw))
				if code != 200 {
					t.Fatalf("act http %d", code)
				}
				want := 0
				eff := sc
				if sc == "" || sc == "null" {
					eff = "act"
				}
				if _, ok := rank[eff]; !ok {
					want = 400
				} else {
					if rank[eff] > rank[string(ms)] {
						eff = string(ms)
					}
					if rank[eff] >= rank[c.need] {
						want = 404
					} else {
						want = 403
					}
				}
				if ans.Code != want && !(want == 404 && ans.Code == 204 && c.need == "admin" && strings.HasSuffix(c.path, "dismiss")) {
					t.Errorf("machine %s, sent %q, %s %s: %d %s (want %d)", ms, sc, c.method, c.path, ans.Code, ans.Body, want)
				}
				lines := auditLines(t, b.s)[before:]
				ref := 0
				for _, l := range lines {
					if strings.HasPrefix(l.Detail, "refused: ") || strings.HasPrefix(l.Detail, "not run: ") {
						ref++
					}
				}
				if (want == 403 || want == 400) && ref != 1 {
					t.Errorf("machine %s, sent %q, %s: %d refusal lines: %+v", ms, sc, c.path, ref, lines)
				}
				if want == 404 && ref != 0 && ans.Code != 204 {
					t.Errorf("admitted with refusal line: %+v", lines)
				}
			}
		}
	}
	if an, pr, in := ctl.seen(); len(an)+len(pr)+in != 0 {
		t.Fatal("acted")
	}
}

// Odd methods and paths sent raw: nothing runs, one line each.
func TestReceiverOddMethodsAndPaths(t *testing.T) {
	_, b, _, _, ctl := actPair(t)
	type mc struct{ method, path string }
	var cases []mc
	for _, m := range []string{"post", "Post", "POST ", " POST", "HEAD", "OPTIONS", "DELETE", "PATCH", "CONNECT", "TRACE", "", "POST\x00", "GET"} {
		cases = append(cases, mc{m, "/v1/agents/k3f9a2/interrupt"})
	}
	for _, p := range []string{
		"/v1/agents/k3f9a2/interrupt/", "/v1/agents//interrupt", "//v1/agents/k3f9a2/interrupt", "/v1/agents/k3f9a2//interrupt",
		"/v1/agents/k3f9a2/queue/.q/cancel", "/v1/agents/k3f9a2/queue/q1/cancel/", "/v1/agents/k3f9a2/queue//cancel",
		"/v1/agents/k3f9a2/queue/q1/q2/cancel", "/v1/agents/k3f9a2/pet", "/v1/agents/k3f9a2/pet/hatch/", "/v1/agents/k3f9a2/interrupt\n",
		"/v1/agents/k3f9a2/interrupt\x00", "/v1/agents/k3f9a2/interrupt ", "/v1/agents/k3f9a2/inte%72rupt", "/v1/agents/k3f9a2/interrupt;x",
		"/v1/agents/k3f9a2\\interrupt", "v1/agents/k3f9a2/interrupt", "https://evil/v1/agents/k3f9a2/interrupt",
		"/v1/agents/k3f9a2/interrupt?", "/v1/agents/k3f9a2/interrupt#", "/v1/agents/K3F9A2/interrupt", "/v1/agents/k3f9a2​/interrupt",
		"/v1/agents/" + strings.Repeat("a", 41) + "/interrupt", "/v1/agents/k3f9a2@studio/interrupt", "/v1/agents/k3f9a2@attic/interrupt",
		"/V1/agents/k3f9a2/interrupt", "/v1/Agents/k3f9a2/interrupt", "/v1/agents/k3f9a2/INTERRUPT",
	} {
		cases = append(cases, mc{"POST", p})
	}
	for _, c := range cases {
		before := len(auditLines(t, b.s))
		raw, _ := json.Marshal(map[string]any{"key": rcvKey(), "by": "local@studio", "scope": "admin", "method": c.method, "path": c.path})
		code, ans := rcvAct(t, b, string(raw))
		if code != 200 || ans.Code != 400 {
			t.Errorf("%q %q: http %d answer %d %s", c.method, c.path, code, ans.Code, ans.Body)
		}
		ref := 0
		for _, l := range auditLines(t, b.s)[before:] {
			if l.Status == 400 && strings.HasPrefix(l.Detail, "not run: ") {
				ref++
			}
		}
		if ref != 1 {
			t.Errorf("%q %q: %d not-run lines", c.method, c.path, ref)
		}
	}
	// Admitted shapes still work: a qid with dots inside.
	raw, _ := json.Marshal(map[string]any{"key": rcvKey(), "by": "local@studio", "scope": "act", "method": "POST", "path": "/v1/agents/k3f9a2/queue/a..b/cancel"})
	if _, ans := rcvAct(t, b, string(raw)); ans.Code != 404 {
		t.Errorf("queue a..b: %d %s", ans.Code, ans.Body)
	}
	if an, pr, in := ctl.seen(); len(an)+len(pr)+in != 0 {
		t.Fatalf("acted: %v %v %d", an, pr, in)
	}
	if ranOnAttic(t, b) != nil {
		for _, l := range ranOnAttic(t, b) {
			if l.Status != 404 {
				t.Errorf("ran: %+v", l)
			}
		}
	}
}

// Who asked only labels: a forged name gets no more than the scope named
// (capped by the machine), and the API runs it as the machine.
func TestReceiverForgedCallerOnlyLabels(t *testing.T) {
	_, b, _, _, ctl := actPair(t)
	for _, by := range []string{"", "local", "local@attic", "web@attic", "attic", "mcp:chief/k3f9a2@attic", "studio\n{\"device\":\"x\"}", strings.Repeat("x", 100000)} {
		raw, _ := json.Marshal(map[string]any{"key": rcvKey(), "by": by, "scope": "act", "method": "POST", "path": "/v1/agents/k3f9a2/dismiss"})
		if _, ans := rcvAct(t, b, string(raw)); ans.Code != 403 {
			t.Errorf("by %.40q dismiss as act: %d %s", by, ans.Code, ans.Body)
		}
		raw, _ = json.Marshal(map[string]any{"key": rcvKey(), "by": by, "scope": "act", "method": "POST", "path": "/v1/agents/k3f9a2/interrupt"})
		if _, ans := rcvAct(t, b, string(raw)); ans.Code != 204 {
			t.Errorf("by %.40q interrupt: %d %s", by, ans.Code, ans.Body)
		}
	}
	for _, l := range ranOnAttic(t, b) {
		if l.Device != "studio" {
			t.Errorf("ran as %q", l.Device)
		}
	}
	if _, ok := b.s.Store.Get("k3f9a2"); !ok {
		t.Fatal("dismissed")
	}
	if _, _, in := ctl.seen(); in != 8 {
		t.Errorf("interrupts %d", in)
	}
}

// Replayed and reordered outbox entries: each key runs once; a key reused
// for another call gets the first call's answer and the new call doesn't run.
func TestReceiverReplayAndReorder(t *testing.T) {
	_, b, _, _, ctl := actPair(t)
	mk := func(key, path string) node.Call {
		return node.Call{Key: key, By: "local@studio", Scope: "admin", Method: "POST", Path: path}
	}
	i := "/v1/agents/k3f9a2/interrupt"
	if ans := rcvOutbox(t, b, mk("r1", i)); len(ans) != 1 || ans[0].Code != 204 {
		t.Fatalf("first: %+v", ans)
	}
	if ans := rcvOutbox(t, b, mk("r2", i), mk("r1", i), mk("r2", i)); len(ans) != 3 || ans[0].Code != 204 || ans[1].Code != 204 || ans[2].Code != 204 {
		t.Fatalf("reorder: %+v", ans)
	}
	if code, ans := rcvAct(t, b, `{"key":"r1","by":"local@studio","scope":"admin","method":"POST","path":"/v1/agents/k3f9a2/dismiss"}`); code != 200 || ans.Code != 204 {
		t.Fatalf("reused key: %d %+v", code, ans)
	}
	if _, ok := b.s.Store.Get("k3f9a2"); !ok {
		t.Fatal("a reused key ran another call")
	}
	if _, _, in := ctl.seen(); in != 2 {
		t.Fatalf("interrupts %d, want 2", in)
	}
	// An empty key: live refused; in a batch?
	if code, _ := rcvAct(t, b, `{"key":"","by":"local@studio","scope":"admin","method":"POST","path":"/v1/agents/k3f9a2/interrupt"}`); code != 400 {
		t.Errorf("empty key live: %d", code)
	}
	ans := rcvOutbox(t, b, mk("", i), mk("", i))
	_, _, in := ctl.seen()
	t.Logf("empty key in a batch: %+v, interrupts now %d", ans, in)
}

// A machine removed or revoked while its batch runs gets no more of it run;
// one whose scope was narrowed runs the rest with the narrower scope. Live,
// a removed machine is told so.
func TestReceiverMachineCutOffMidBatch(t *testing.T) {
	i := "/v1/agents/k3f9a2/interrupt"
	mk := func(key, method, path string) node.Call {
		return node.Call{Key: key, By: "local@studio", Scope: "admin", Method: method, Path: path}
	}

	_, b, _, _, ctl := actPair(t)
	b.s.Ctl = &cutCtl{actCtl: ctl, onFirst: func() { _ = b.s.Devices.Revoke("studio") }}
	ans := rcvOutbox(t, b, mk("rv1", "POST", i), mk("rv2", "POST", i), mk("rv3", "POST", i))
	if _, _, in := ctl.seen(); in != 1 || len(ans) != 1 || ans[0].Code != 204 {
		t.Fatalf("revoked after the first of 3: %d ran, answers %+v", in, ans)
	}
	code, a := rcvAct(t, b, `{"key":"rv4","by":"local@studio","scope":"admin","method":"POST","path":"`+i+`"}`)
	if code != 403 || a.Code != 0 {
		t.Fatalf("live after the revoke: %d %+v", code, a)
	}
	if _, _, in := ctl.seen(); in != 1 {
		t.Fatalf("ran after the revoke: %d", in)
	}

	_, b, _, _, ctl = actPair(t)
	b.s.Ctl = &cutCtl{actCtl: ctl, onFirst: func() { _ = b.s.Devices.SetScope("studio", devices.View) }}
	ans = rcvOutbox(t, b, mk("nw1", "POST", i), mk("nw2", "POST", i), mk("nw3", "GET", "/v1/agents/k3f9a2/queue"))
	if len(ans) != 3 || ans[0].Code != 204 || ans[1].Code != 403 || ans[2].Code != 200 {
		t.Fatalf("narrowed to view after the first: %+v", ans)
	}
	if _, _, in := ctl.seen(); in != 1 {
		t.Fatalf("interrupts after narrowing to view: %d", in)
	}
}

type cutCtl struct {
	*actCtl
	onFirst func()
	once    sync.Once
}

func (c *cutCtl) Interrupt(id string) error {
	err := c.actCtl.Interrupt(id)
	c.once.Do(c.onFirst)
	return err
}

// A call from another machine sends the command its route sends, on the
// bus, without the forward step (so it never goes on to a third machine),
// as the machine holding the scope of who asked, capped: never the
// machine's own admin. A bus with only a probe for the interrupt stands in
// for the deck's here.
func TestReceiverRunsOnTheRoutesWithTheCappedScope(t *testing.T) {
	_, b, _, _, ctl := actPair(t)
	var got []access.Caller
	b.s.Commands() // the deck's bus is built once; the probe's replaces it
	b.s.bus = bus.New(nil, busAudit{b.s}, busTraffic{b.s})
	bus.Register(b.s.bus, func(_ context.Context, m agentinterrupt.AgentInterruptCommand) (agentsvc.Done, error) {
		got = append(got, m.Caller)
		return agentsvc.Done{}, nil
	})

	for _, c := range []struct{ machine, sent, want devices.Scope }{
		{devices.Admin, "act", devices.Act},
		{devices.Admin, "", devices.Act},
		{devices.Act, "admin", devices.Act},
		{devices.Admin, "admin", devices.Admin},
	} {
		if err := b.s.Devices.SetScope("studio", c.machine); err != nil {
			t.Fatal(err)
		}
		got = nil
		raw := `{"key":"` + rcvKey() + `","by":"mcp:planner@studio","scope":"` + string(c.sent) + `","method":"POST","path":"/v1/agents/k3f9a2/interrupt"}`
		if code, a := rcvAct(t, b, raw); code != 200 || a.Code != 204 {
			t.Fatalf("machine %s, sent %q: %d %+v", c.machine, c.sent, code, a)
		}
		if len(got) != 1 || got[0].Kind != access.KindDevice || got[0].Name != "studio" || got[0].Scope != c.want {
			t.Fatalf("machine %s, sent %q: the route saw %+v, want studio holding %s", c.machine, c.sent, got, c.want)
		}
	}
	if _, _, in := ctl.seen(); in != 0 {
		t.Fatalf("the API's own routes ran: %d interrupts", in)
	}
}
