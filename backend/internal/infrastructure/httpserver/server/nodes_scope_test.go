package server

// A call from another machine runs with the scope of the caller who asked
// there, never with the machine's own (admin), and only when it reads, with
// the forward rule, as one of the API's calls for one of this machine's
// agents. Two machines on real TLS listeners (actPair): studio sends,
// attic runs.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// sendRaw has studio send attic a call as it is, over the real link: what
// a sender with a bug, or an older one, could send.
func sendRaw(t *testing.T, a *deck, c machines.Call) machines.Answer {
	t.Helper()
	ans, waiting, _, err := a.s.Node.Forward(context.Background(), "attic", c, true)
	if err != nil || waiting != nil {
		t.Fatalf("%s %s: not run now: %v %+v", c.Method, c.Path, err, waiting)
	}
	return ans
}

// ranOnAttic is what attic's API ran: its audit lines with a status for a
// /v1 call, by its machine (studio).
func ranOnAttic(t *testing.T, b *deck) []devices.AuditEntry {
	var out []devices.AuditEntry
	for _, l := range auditLines(t, b.s) {
		_, path, _ := strings.Cut(l.Action, " ")
		if l.Device == "studio" && strings.HasPrefix(path, "/v1/") && l.Status != 0 &&
			!strings.HasPrefix(l.Detail, "refused: ") && !strings.HasPrefix(l.Detail, "not run: ") {
			out = append(out, l)
		}
	}
	return out
}

// The receiving machine checks a call with the scope of who asked, not its
// trust in the machine: view and act can't do admin things there, act
// can't when the sender says nothing, and a scope that isn't one runs
// nothing.
func TestForwardedCallHoldsTheCallersScope(t *testing.T) {
	a, b, _, _, ctl := actPair(t)
	// A machine older than 0.8.0 sends no scope: the refusal says why, and what to do.
	const old07 = "mcp:planner@studio may act, this needs admin: studio runs agents deck older than 0.8.0, which doesn't say who asked there, so its calls may only act here. Update agents deck on studio to make this change from there, or make it on the machine the agent runs on"
	for _, c := range []struct {
		scope, method, path, body string
		code                      int
		words                     string
	}{
		{"act", "POST", "/v1/agents/k3f9a2/dismiss", "", 403, "mcp:planner@studio may act, this needs admin"},
		{"act", "POST", "/v1/agents/k3f9a2/resume", "", 403, "mcp:planner@studio may act, this needs admin"},
		{"act", "POST", "/v1/agents/k3f9a2/handoff", `{"account":"work"}`, 403, "mcp:planner@studio may act, this needs admin"},
		{"act", "PUT", "/v1/agents/k3f9a2/rank", `{"rank":10}`, 403, "mcp:planner@studio may act, this needs admin"},
		{"act", "PUT", "/v1/agents/k3f9a2/project", `{"project":""}`, 403, "mcp:planner@studio may act, this needs admin"},
		{"view", "POST", "/v1/agents/k3f9a2/prompt", `{"text":"x","mode":"now"}`, 403, "mcp:planner@studio may view, this needs act"},
		{"view", "POST", "/v1/agents/k3f9a2/interrupt", "", 403, "mcp:planner@studio may view, this needs act"},
		{"view", "POST", "/v1/agents/k3f9a2/answer", `{"promptId":"p1","key":"1"}`, 403, "mcp:planner@studio may view, this needs act"},
		{"view", "POST", "/v1/agents/k3f9a2/dismiss", "", 403, "mcp:planner@studio may view, this needs admin"},
		{"", "POST", "/v1/agents/k3f9a2/dismiss", "", 403, old07},
		{"", "PUT", "/v1/agents/k3f9a2/rank", `{"rank":10}`, 403, old07},
		{"root", "POST", "/v1/agents/k3f9a2/interrupt", "", 400, "bad scope"},
		{"Admin", "POST", "/v1/agents/k3f9a2/dismiss", "", 400, "bad scope"},
	} {
		a1 := sendRaw(t, a, machines.Call{By: "mcp:planner@studio", Scope: c.scope, Method: c.method, Path: c.path, Body: []byte(c.body)})
		var e struct{ Error string }
		_ = json.Unmarshal(a1.Body, &e)
		if a1.Code != c.code || e.Error != c.words {
			t.Errorf("%s %s as %q: %d %s", c.method, c.path, c.scope, a1.Code, a1.Body)
		}
	}
	if r := ranOnAttic(t, b); len(r) != 0 {
		t.Fatalf("attic ran: %+v", r)
	}
	if _, ok := b.s.Store.Get("k3f9a2"); !ok {
		t.Fatal("attic's agent was dismissed")
	}
	if n, _ := b.s.Store.Rank("k3f9a2"); n == 10 {
		t.Fatal("attic's agent was ranked")
	}
	answers, prompts, interrupts := ctl.seen()
	if len(answers)+len(prompts)+interrupts != 0 {
		t.Fatalf("acted on: %v %v %d", answers, prompts, interrupts)
	}
	// Each refusal has its line on attic: who asked is in the line before.
	var refusals int
	for _, l := range auditLines(t, b.s) {
		if l.Device == "studio" && (l.Status == 403 || l.Status == 400) {
			refusals++
			if l.Detail != "refused: act, needs admin" && l.Detail != "refused: view, needs act" && l.Detail != "refused: view, needs admin" &&
				l.Detail != "not run: no such scope" {
				t.Errorf("refusal line: %+v", l)
			}
		}
	}
	if refusals != 13 {
		t.Errorf("%d refusal lines on attic, want 13", refusals)
	}

	// What they may do still runs, as studio, holding the caller's scope:
	// act interrupts and answers, view reads the queue, admin ranks.
	for _, c := range []struct {
		scope, method, path, body string
		code                      int
	}{
		{"act", "POST", "/v1/agents/k3f9a2/interrupt", "", 204},
		{"", "POST", "/v1/agents/k3f9a2/answer", `{"promptId":"p1","key":"1"}`, 204},
		{"view", "GET", "/v1/agents/k3f9a2/queue", "", 200},
		{"admin", "PUT", "/v1/agents/k3f9a2/rank", `{"rank":10}`, 204},
	} {
		if a1 := sendRaw(t, a, machines.Call{By: "local@studio", Scope: c.scope, Method: c.method, Path: c.path, Body: []byte(c.body)}); a1.Code != c.code {
			t.Errorf("%s %s as %q: %d %s", c.method, c.path, c.scope, a1.Code, a1.Body)
		}
	}
	if answers, _, interrupts := ctl.seen(); len(answers) != 1 || interrupts != 1 {
		t.Errorf("attic's agent: answers %v interrupts %d", answers, interrupts)
	}
	if n, _ := b.s.Store.Rank("k3f9a2"); n != 10 {
		t.Errorf("rank %d", n)
	}
}

// A machine with less than admin here gives its callers no more than it
// holds: its admin caller may only act.
func TestForwardedCallNeverMoreThanTheMachine(t *testing.T) {
	a, b, _, _, ctl := actPair(t)
	if err := b.s.Devices.SetScope("studio", access.Act); err != nil {
		t.Fatal(err)
	}
	if a1 := sendRaw(t, a, machines.Call{By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/agents/k3f9a2/dismiss"}); a1.Code != 403 {
		t.Fatalf("dismiss: %d %s", a1.Code, a1.Body)
	}
	if a1 := sendRaw(t, a, machines.Call{By: "local@studio", Scope: "admin", Method: "POST", Path: "/v1/agents/k3f9a2/interrupt"}); a1.Code != 204 {
		t.Fatalf("interrupt: %d %s", a1.Code, a1.Body)
	}
	if _, _, n := ctl.seen(); n != 1 {
		t.Fatalf("interrupts: %d", n)
	}
	if _, ok := b.s.Store.Get("k3f9a2"); !ok {
		t.Fatal("dismissed")
	}
}

// The forward rule holds on the receiving side too: a call whose path
// doesn't read as one of the API's calls for one of attic's own agents
// never runs there, whatever the sender says its scope is. Every odd id of
// the MCP tests, as an id and as a call, live and through the outbox.
func TestOddCallsNeverRunOnTheReceiver(t *testing.T) {
	a, b, ra, rb, ctl := actPair(t)
	var paths []string
	for _, id := range oddIDs {
		local := strings.Replace(id, "@a", "", 1)
		paths = append(paths, "/v1/agents/"+local+"/interrupt", "/v1/agents/k3f9a2/"+strings.TrimPrefix(local, "k3f9a2"))
	}
	paths = append(paths, "/v1/agents/k3f9a2@a/interrupt", "/v1/agents/k3f9a2@s/interrupt", "/v1/agents/k3f9a2/interrupt?x=1",
		"/v1/agents/k3f9a2/dismiss%3F/interrupt", "/v1/agents/k3f9a2/queue/q1%2F..%2F..%2Fdismiss/cancel",
		"/v1/agents/k3f9a2/queue/../../dismiss/cancel", "/v1/agents/k3f9a2/nothing", "/v1/order", "/v1/restore/", "/v1/live/s1/add",
		"/v1/links/k3f9a2/b7c1d0", "/v1/agents/k3f9a2", "/v1/agents/k3f9a2/", "/node/v1/leave", "")
	for _, p := range paths {
		for _, method := range []string{"POST", "PUT"} {
			if a1 := sendRaw(t, a, machines.Call{By: "local@studio", Scope: "admin", Method: method, Path: p, Body: []byte(`{"rank":10}`)}); a1.Code != 400 {
				t.Errorf("%s %q: %d %s", method, p, a1.Code, a1.Body)
			}
		}
	}
	// Apart, then back: the same through the outbox.
	ra.down()
	rb.down()
	waitFor(t, "attic away", 3*time.Second, func() bool { return !reachable(a, "attic") })
	for _, p := range paths[:10] {
		if _, err := a.s.Node.Enqueue("attic", "local@studio", "POST", p, nil); err != nil {
			t.Fatal(err)
		}
	}
	ra.up(t, ra.addr)
	rb.up(t, rb.addr)
	waitFor(t, "the outbox went", node.BackoffMax+5*time.Second, func() bool { return a.s.Node.Pending("attic") == 0 })
	for _, ans := range a.s.Node.Answers("attic") {
		if ans.Code != 400 {
			t.Errorf("outbox answer: %+v", ans)
		}
	}
	if r := ranOnAttic(t, b); len(r) != 0 {
		t.Fatalf("attic ran: %+v", r)
	}
	answers, prompts, interrupts := ctl.seen()
	if len(answers)+len(prompts)+interrupts != 0 {
		t.Fatalf("acted on: %v %v %d", answers, prompts, interrupts)
	}
	if _, ok := b.s.Store.Get("k3f9a2"); !ok {
		t.Fatal("attic's agent is gone")
	}
}

// From studio's side: each of the odd ids, escaped into the API's path as
// a client would, over the socket and from a board, as an act and an admin
// caller: nothing reaches attic.
func TestOddIDsInThePathNeverLeave(t *testing.T) {
	a, b, _, _, ctl := actPair(t)
	u := a.s.UnixHandler(nil)
	for _, id := range oddIDs {
		for _, call := range []string{"interrupt", "dismiss", "prompt", "queue/q1/cancel"} {
			p := "/v1/agents/" + url.PathEscape(id) + "/" + call
			w := httptest.NewRecorder()
			u.ServeHTTP(w, httptest.NewRequest("POST", p, strings.NewReader(`{"text":"x"}`)))
			for _, sc := range []access.Scope{access.Act, access.Admin} {
				asDevice(a.s, devices.Device{Name: "panel", Scope: sc}, "POST", p, []byte(`{"text":"x"}`))
			}
		}
	}
	for _, l := range auditLines(t, b.s) {
		if strings.Contains(l.Action, "/v1/") {
			t.Fatalf("attic heard %s (%d) for %s", l.Action, l.Status, l.Device)
		}
	}
	answers, prompts, interrupts := ctl.seen()
	if len(answers)+len(prompts)+interrupts != 0 {
		t.Fatalf("acted on: %v %v %d", answers, prompts, interrupts)
	}
}

// A refused forward has its line: the call, 400, "not sent".
func TestForwardRefusalHasItsLine(t *testing.T) {
	a, b, _, _, _ := actPair(t)
	w := httptest.NewRecorder()
	a.s.UnixHandler(nil).ServeHTTP(w, httptest.NewRequest("POST", "/v1/agents/k3f9a2@a/dismiss%3F/interrupt", nil))
	if w.Code != http.StatusBadRequest || w.Body.String() != "{\"error\":\"bad path\"}\n" {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	// Two lines after the join's: the forward's, then the API's own.
	lines := auditLines(t, a.s)
	if len(lines) != 3 {
		t.Fatalf("lines: %+v", lines)
	}
	if l := lines[1]; l.Device != "local" || l.Action != "forward POST /v1/agents/k3f9a2@a/dismiss?/interrupt" || l.Status != 400 ||
		l.Detail != "not sent: not a call for an agent" {
		t.Fatalf("forward line: %+v", l)
	}
	if l := lines[2]; l.Device != "local" || l.Action != "POST /v1/agents/k3f9a2@a/dismiss?/interrupt" || l.Status != 400 {
		t.Fatalf("API line: %+v", l)
	}
	for _, l := range auditLines(t, b.s) {
		if strings.Contains(l.Action, "/v1/") {
			t.Fatalf("attic heard: %+v", l)
		}
	}
}

// A rank for another machine's agent runs the edit rule here, for the agent
// that calls: an agent ranks others below it, to below its own rank; what
// the rule refuses never leaves, what it allows changes the rank there.
func TestRemoteRankRunsTheEditRuleForTheCallingAgent(t *testing.T) {
	a, b, _, _, _ := actPair(t)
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
	a.s.Tokens = &devices.Tokens{Path: filepath.Join(a.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	for _, c := range []struct {
		who  string
		rank int
		code int
	}{
		{"mcp:chief/a1b2c3", 90, 403}, // not below itself
		{"mcp:chief/d4e5f6", 10, 403}, // attic's agent isn't below it
		{"mcp:chief/zzzzzz", 10, 403}, // an agent the deck doesn't know
		{"mcp:chief", 10, 403},        // no agent: can't tell who calls
		{"mcp:chief/a1b2c3", 40, 204},
	} {
		body := `{"rank": ` + itoa(c.rank) + `}`
		if code, out := as(a.s, c.who, "PUT", "/v1/agents/k3f9a2@a/rank", body); code != c.code {
			t.Errorf("%s ranks %d: %d %s", c.who, c.rank, code, out)
		}
	}
	if n, _ := b.s.Store.Rank("k3f9a2"); n != 40 {
		t.Fatalf("rank on attic: %d", n)
	}
	var ranks int
	for _, l := range auditLines(t, b.s) {
		if l.Action == "PUT /v1/agents/k3f9a2/rank" && l.Status != 0 {
			ranks++
		}
	}
	if ranks != 1 {
		t.Fatalf("attic ran %d ranks, want 1", ranks)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
