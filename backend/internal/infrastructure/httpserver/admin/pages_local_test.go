package admin

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/cpumeter"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	cpuguardrule "github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/boarddesk"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// pageCalls are the routes M04c put on the bus: agent restarts, MCP tokens,
// pairing, the CPU page, the status line and the jobs, one request each.
var pageCalls = []struct{ method, path, body string }{
	{"GET", "/admin/v1/system", ""},
	{"GET", "/admin/v1/agents/a1/restart", ""},
	{"POST", "/admin/v1/agents/a1/restart", `{"force":true}`},
	{"POST", "/admin/v1/agents/restart-idle", `{"dry":true}`},
	{"GET", "/admin/v1/mcp", ""},
	{"POST", "/admin/v1/mcp/tokens", `{"name":"laptop","scope":"view"}`},
	{"POST", "/admin/v1/mcp/tokens/old-laptop/revoke", ""},
	{"POST", "/admin/v1/pair", `{"name":"desk-panel"}`},
	{"GET", "/admin/v1/cpu?top=3", ""},
	{"POST", "/admin/v1/cpu/release", ""},
	{"POST", "/admin/v1/cpu/slow/a1", ""},
	{"POST", "/admin/v1/cpu/full-speed/a1", ""},
	{"GET", "/admin/v1/jobs", ""},
	{"GET", "/admin/v1/jobs/j-none", ""},
	{"GET", "/admin/v1/events", ""},
}

// fakeRestarts records every restart asked of it.
type fakeRestarts struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeRestarts) note(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeRestarts) Restart(id string, force, dry bool) model.RestartResult {
	f.note(fmt.Sprintf("restart %s force=%v dry=%v", id, force, dry))
	switch {
	case id == "gone":
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}
	case id == "busy":
		return model.RestartResult{ID: id, Title: "fix it", Result: model.RestartSkipped, Reason: "it is working"}
	case dry:
		return model.RestartResult{ID: id, Title: "fix it", Result: model.RestartWould}
	}
	return model.RestartResult{ID: id, Title: "fix it", Result: model.RestartStarted}
}

func (f *fakeRestarts) RestartIdle(dry bool) []model.RestartResult {
	f.note(fmt.Sprintf("idle dry=%v", dry))
	return []model.RestartResult{{ID: "a2", Title: "docs", Result: model.RestartWould}}
}

func (f *fakeRestarts) RestartStatus(id string) model.RestartResult {
	f.note("status " + id)
	if id == "a1" {
		return model.RestartResult{ID: "a1", Title: "fix it", Result: model.RestartDone}
	}
	return model.RestartResult{}
}

func (f *fakeRestarts) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// pageMark is the stand-in listener's mark on a call it audits.
type pageMark struct{}

// pages is a rig with every part these routes reach: fake restarts, MCP
// tokens and the device registry in its folder, the network listener on
// for pairing, the CPU meters, a busy guard and background mode, and an
// audit log. Its handler is a stand-in for the listener: it marks every
// call that changes something and writes that call's line with its
// status, as server.Audited and the listeners' wrapper do.
type pages struct {
	*rig
	restarts *fakeRestarts
	prio     bgPrio
	audit    string
	logs     *bytes.Buffer
	listener http.Handler
}

func pagesRig(t *testing.T) *pages {
	t.Helper()
	p := &pages{rig: newRig(t), restarts: &fakeRestarts{}, prio: bgPrio{}, logs: &bytes.Buffer{}}
	a := p.a
	a.Restarter = p.restarts
	a.Tokens = &devices.Tokens{Path: filepath.Join(p.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	a.MCPURL, a.Exe = "http://127.0.0.1:7342/mcp", "/opt/made-up/agentctl"
	a.PairInfo = func() (string, string) { return "https://192.0.2.10:7341", "SHA256:made-up" }
	a.CPU = func() cpumeter.Report {
		return cpumeter.Report{Budget: 2, Machine: &cpumeter.Machine{Available: true, Now: 42}}
	}
	a.CPUTop = func(n int) cpumeter.Top {
		return cpumeter.Top{Available: true, Users: []cpumeter.User{{Kind: "deck", Name: "agents deck", Processes: n}}}
	}
	g := cpuguard.New(steadyMeter(92))
	s := &cpuguard.Slower{Guard: g, Prio: p.prio, Self: 600, Cores: 10,
		Agents: func() []cpuguardrule.Terminal {
			return []cpuguardrule.Terminal{{TTY: "/dev/ttys003", ID: "a1", Title: "fix it"}}
		},
		List: func() ([]cpuguardrule.Process, error) {
			return []cpuguardrule.Process{{PID: 700, TTY: "ttys003", CPU: 80, Comm: "claude"}}, nil
		}}
	g.Slowed, g.SlowedByYou = s.Slowed, s.SlowedByYou
	g.Queued = func() int { return 2 }
	g.Step()
	a.Guard, a.Slower = g, s
	p.audit = filepath.Join(p.dir, "audit.log")
	a.Audit = &devices.Audit{Path: p.audit}
	a.Audited = func(ctx context.Context) bool { v, _ := ctx.Value(pageMark{}).(bool); return v }
	p.listener = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			p.h.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), pageMark{}, true))
		sw := &statusOf{ResponseWriter: w, code: http.StatusOK}
		p.h.ServeHTTP(sw, r)
		a.Audit.Log(devices.AuditEntry{Device: a.caller(r).String(), Action: r.Method + " " + r.URL.Path, Status: sw.code})
	})
	log.SetOutput(p.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return p
}

type statusOf struct {
	http.ResponseWriter
	code int
}

func (w *statusOf) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusOf) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// call sends one request through the stand-in listener: status, content
// type and body. The events stream ends when the request does.
func (p *pages) call(t *testing.T, method, path, body string) (int, string, string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	if path == "/admin/v1/events" {
		cancel() // the stream writes its first event and stops
	}
	defer cancel()
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	p.listener.ServeHTTP(w, req)
	return w.Code, w.Header().Get("Content-Type"), w.Body.String()
}

func (p *pages) lines(t *testing.T) []devices.AuditEntry { return auditLines(t, p.audit) }

// Every one of these routes works on this computer only, for admin: from
// the network (even with admin), from this computer with less than admin,
// and with no caller at all, each is refused with 403 before it does
// anything, and the refusal has one audit line.
func TestPagesRefused(t *testing.T) {
	for _, c := range []struct {
		by   access.Caller
		want string
	}{
		{access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network), "this works on this computer only"},
		{access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.View, access.Network), "desk-panel may view, this needs admin"},
		{access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local), "local may act, this needs admin"},
		{access.Caller{}, ""},
	} {
		p := pagesRig(t)
		by := c.by
		p.a.Caller = func(*http.Request) access.Caller { return by }
		before, _ := p.a.Guard.State()
		for _, call := range pageCalls {
			code, ctype, body := p.call(t, call.method, call.path, call.body)
			var out map[string]string
			_ = json.Unmarshal([]byte(body), &out)
			if code != http.StatusForbidden || ctype != "application/json" || out["error"] == "" || c.want != "" && out["error"] != c.want {
				t.Errorf("%s %s as %s: %d %s %s", call.method, call.path, by, code, ctype, body)
			}
		}
		lines := p.lines(t)
		if len(lines) != len(pageCalls) {
			t.Fatalf("%s: %d audit lines for %d refusals: %+v", by, len(lines), len(pageCalls), lines)
		}
		for i, l := range lines {
			path, _, _ := strings.Cut(pageCalls[i].path, "?")
			if l.Status != http.StatusForbidden || l.Action != pageCalls[i].method+" "+path || l.Device != by.String() {
				t.Errorf("%s line %d: %+v", by, i, l)
			}
		}
		if got := p.restarts.log(); len(got) != 0 {
			t.Errorf("%s: restarts asked: %v", by, got)
		}
		if got := p.a.Tokens.List(); len(got) != 0 {
			t.Errorf("%s: tokens made: %+v", by, got)
		}
		if _, err := os.Stat(p.a.Tokens.Path); !os.IsNotExist(err) {
			t.Errorf("%s: mcp-tokens.json written: %v", by, err)
		}
		if after, _ := p.a.Guard.State(); after.Released != before.Released || len(after.Slowed) != 0 || len(p.prio) != 0 {
			t.Errorf("%s: the guard changed: %+v, prio %v", by, after, p.prio)
		}
	}
}

// From this computer, each route answers as it always has, and has one
// audit line: the listener's for a call that changes something, none for a
// GET. The bus writes none of its own.
func TestPagesFromThisComputer(t *testing.T) {
	p := pagesRig(t)
	p.a.Tokens.Create("old-laptop", access.View)
	want := []int{200, 200, 202, 200, 200, 200, 204, 200, 200, 200, 200, 200, 200, 404, 200}
	var posts int
	for i, c := range pageCalls {
		code, ctype, body := p.call(t, c.method, c.path, c.body)
		if code != want[i] {
			t.Errorf("%s %s: %d %s", c.method, c.path, code, body)
		}
		if c.path == "/admin/v1/events" {
			if ctype != "text/event-stream" || !strings.HasPrefix(body, "event: system\ndata: {\"version\":\"0.1.0\"") {
				t.Errorf("events: %s %q", ctype, body)
			}
		} else if code != 204 && ctype != "application/json" {
			t.Errorf("%s %s: %s", c.method, c.path, ctype)
		}
		if c.method != "GET" {
			posts++
		}
	}
	lines := p.lines(t)
	if len(lines) != posts {
		t.Fatalf("%d audit lines for %d calls that change something: %+v", len(lines), posts, lines)
	}
	if got, want := p.restarts.log(), []string{"status a1", "restart a1 force=true dry=false", "idle dry=true"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("restarts: %v, want %v", got, want)
	}
}

// Without the listener's mark the bus writes each command's line itself,
// with the names the path has; still one line per call.
func TestPagesAuditedByTheBus(t *testing.T) {
	p := pagesRig(t)
	p.a.Audited = nil
	p.a.Tokens.Create("old-laptop", access.View)
	for _, c := range pageCalls {
		if c.method == "POST" {
			req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			p.h.ServeHTTP(httptest.NewRecorder(), req)
		}
	}
	var got []string
	for _, l := range p.lines(t) {
		got = append(got, fmt.Sprintf("%s %s %d", l.Device, l.Action, l.Status))
	}
	want := []string{
		"local POST /admin/v1/agents/a1/restart 200",
		"local POST /admin/v1/agents/restart-idle 200",
		"local POST /admin/v1/mcp/tokens 200",
		"local POST /admin/v1/mcp/tokens/old-laptop/revoke 200",
		"local POST /admin/v1/pair 200",
		"local POST /admin/v1/cpu/release 200",
		"local POST /admin/v1/cpu/slow/a1 200",
		"local POST /admin/v1/cpu/full-speed/a1 200",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The restart routes ask for the agent the path names, with the body's
// force and dry, and answer with the restart's own status.
func TestAgentRestartRoutes(t *testing.T) {
	p := pagesRig(t)
	for _, c := range []struct {
		path, body string
		code       int
		want       string
	}{
		{"/admin/v1/agents/a7/restart", "", 202, `{"id":"a7","title":"fix it","result":"restarting"}`},
		{"/admin/v1/agents/a8/restart", `{"dry":true}`, 200, `{"id":"a8","title":"fix it","result":"would restart"}`},
		{"/admin/v1/agents/busy/restart", `{"force":false}`, 409, `{"id":"busy","title":"fix it","result":"skipped","reason":"it is working"}`},
		{"/admin/v1/agents/gone/restart", `not json`, 404, `{"id":"gone","result":"failed","reason":"no such agent"}`},
		{"/admin/v1/agents/restart-idle", `{"dry":false}`, 200, `{"results":[{"id":"a2","title":"docs","result":"would restart"}]}`},
	} {
		code, _, body := p.call(t, "POST", c.path, c.body)
		if code != c.code || strings.TrimSpace(body) != c.want {
			t.Errorf("%s %s: %d %s", c.path, c.body, code, body)
		}
	}
	for _, g := range [][2]string{
		{"/admin/v1/agents/a1/restart", `{"id":"a1","title":"fix it","result":"restarted"}`},
		{"/admin/v1/agents/a9/restart", `{"id":"a9","result":""}`},
	} {
		path, want := g[0], g[1]
		if code, _, body := p.call(t, "GET", path, ""); code != 200 || strings.TrimSpace(body) != want {
			t.Errorf("GET %s: %d %s", path, code, body)
		}
	}
	want := []string{"restart a7 force=false dry=false", "restart a8 force=false dry=true", "restart busy force=false dry=false",
		"restart gone force=false dry=false", "idle dry=false", "status a1", "status a9"}
	if got := p.restarts.log(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("restarts:\n%v\nwant:\n%v", got, want)
	}
	p.a.Restarter = nil
	for _, c := range [][2]string{{"POST", "/admin/v1/agents/a1/restart"}, {"GET", "/admin/v1/agents/a1/restart"}, {"POST", "/admin/v1/agents/restart-idle"}} {
		if code, _, body := p.call(t, c[0], c[1], ""); code != 501 || strings.TrimSpace(body) != `{"error":"restarting agents isn't available here"}` {
			t.Errorf("no restarts, %s %s: %d %s", c[0], c[1], code, body)
		}
	}
}

// A new MCP token is in its answer this once, with its commands, and
// nowhere else: not in an audit line, the log or the tokens file, and not
// in the list. Refusals keep their words and statuses.
func TestMCPTokenRoutes(t *testing.T) {
	p := pagesRig(t)
	code, _, body := p.call(t, "POST", "/admin/v1/mcp/tokens", `{"name":" laptop "}`)
	var made struct {
		Commands    map[string]string
		Name, Scope string
		Token, URL  string
	}
	if err := json.Unmarshal([]byte(body), &made); err != nil || code != 200 || made.Name != "laptop" || made.Scope != "act" ||
		len(made.Token) < 20 || made.URL != p.a.MCPURL {
		t.Fatalf("create: %d %s", code, body)
	}
	if want := `"commands":{"http":"claude mcp add --transport http agents-deck http://127.0.0.1:7342/mcp --header \"Authorization: Bearer ` +
		made.Token + `\"","stdio":"claude mcp add agents-deck -e AGENTSDECK_MCP_TOKEN=` + made.Token + ` -- /opt/made-up/agentctl mcp"}`; !strings.HasPrefix(body, "{"+want+",") {
		t.Errorf("answer:\n%s", body)
	}
	code, _, list := p.call(t, "GET", "/admin/v1/mcp", "")
	if code != 200 || !strings.Contains(list, `"name":"laptop"`) || !strings.Contains(list, `"agentctl":"/opt/made-up/agentctl"`) ||
		strings.Contains(list, made.Token) || strings.Contains(list, devices.HashToken(made.Token)) {
		t.Errorf("list: %d %s", code, list)
	}
	file, err := os.ReadFile(p.a.Tokens.Path)
	fi, _ := os.Stat(p.a.Tokens.Path)
	if err != nil || fi.Mode().Perm() != 0o600 || bytes.Contains(file, []byte(made.Token)) {
		t.Errorf("mcp-tokens.json: %v %v\n%s", fi.Mode(), err, file)
	}
	// The file is replaced whole (a new file renamed over it), never
	// rewritten in place, so a crash leaves the old list or the new one.
	if code, _, _ := p.call(t, "POST", "/admin/v1/mcp/tokens", `{"name":"phone"}`); code != 200 {
		t.Fatalf("second token: %d", code)
	}
	if fi2, err := os.Stat(p.a.Tokens.Path); err != nil || os.SameFile(fi, fi2) || fi2.Mode().Perm() != 0o600 {
		t.Errorf("mcp-tokens.json was written in place: %v", err)
	}
	p.call(t, "POST", "/admin/v1/mcp/tokens/phone/remove", "")
	for _, c := range []struct{ path, body, want string }{
		{"/admin/v1/mcp/tokens", `{"name":"laptop"}`, ""},
		{"/admin/v1/mcp/tokens", `{"name":"x","scope":"root"}`, ""},
		{"/admin/v1/mcp/tokens", `{bad`, "the body is not valid JSON"},
		{"/admin/v1/mcp/tokens/laptop/rename", "", "unknown action: revoke or remove"},
		{"/admin/v1/mcp/tokens/nobody/revoke", "", "no such token"},
		{"/admin/v1/mcp/tokens/laptop/revoke", "", ""},
		{"/admin/v1/mcp/tokens/laptop/remove", "", ""},
	} {
		code, _, body := p.call(t, "POST", c.path, c.body)
		if c.want != "" && !strings.Contains(body, c.want) || code < 204 {
			t.Errorf("%s %s: %d %s", c.path, c.body, code, body)
		}
	}
	if l := p.a.Tokens.List(); len(l) != 0 {
		t.Errorf("tokens left: %+v", l)
	}
	audit, _ := os.ReadFile(p.audit)
	if bytes.Contains(audit, []byte(made.Token)) || strings.Contains(p.logs.String(), made.Token) {
		t.Errorf("the token leaked:\naudit %s\nlog %s", audit, p.logs.String())
	}
	if n := len(p.lines(t)); n != 10 {
		t.Errorf("%d audit lines for 10 calls", n)
	}
	p.a.Tokens = nil
	for _, c := range [][2]string{{"GET", "/admin/v1/mcp"}, {"POST", "/admin/v1/mcp/tokens"}, {"POST", "/admin/v1/mcp/tokens/laptop/bogus"}} {
		if code, _, body := p.call(t, c[0], c[1], ""); code != 503 || strings.TrimSpace(body) != `{"error":"MCP is not available on this service"}` {
			t.Errorf("no MCP, %s %s: %d %s", c[0], c[1], code, body)
		}
	}
}

// A pairing code is in its answer only, redeems once for the name and
// scope asked, and is never in an audit line or the log.
func TestPairRoute(t *testing.T) {
	p := pagesRig(t)
	code, _, body := p.call(t, "POST", "/admin/v1/pair", `{"name":"desk-panel","scope":"act"}`)
	var out map[string]string
	_ = json.Unmarshal([]byte(body), &out)
	if code != 200 || out["name"] != "desk-panel" || out["scope"] != "act" || out["url"] != "https://192.0.2.10:7341" ||
		out["ca"] != "SHA256:made-up" || out["expires"] == "" || len(out["code"]) != 20 ||
		!strings.HasPrefix(body, `{"ca":"SHA256:made-up","code":"`+out["code"]+`","expires":"`) {
		t.Fatalf("pair: %d %s", code, body)
	}
	audit, _ := os.ReadFile(p.audit)
	if bytes.Contains(audit, []byte(out["code"])) || strings.Contains(p.logs.String(), out["code"]) {
		t.Errorf("the code leaked:\naudit %s\nlog %s", audit, p.logs.String())
	}
	eq := func(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
	if name, sc, ok := p.a.Devices.RedeemPairingCode(out["code"], eq); !ok || name != "desk-panel" || sc != access.Act {
		t.Errorf("redeem: %s %s %v", name, sc, ok)
	}
	for _, c := range []struct {
		body string
		code int
	}{
		{`{"name":"desk-panel","scope":"root"}`, 400},
		{`{"name":""}`, 400},
		{`{"name"`, 400},
	} {
		if code, _, body := p.call(t, "POST", "/admin/v1/pair", c.body); code != c.code {
			t.Errorf("%s: %d %s", c.body, code, body)
		}
	}
	p.a.PairInfo = func() (string, string) { return "", "" }
	if code, _, body := p.call(t, "POST", "/admin/v1/pair", `{"name":"desk-panel"}`); code != 409 || !strings.Contains(body, "Let paired devices connect") {
		t.Errorf("listener off: %d %s", code, body)
	}
	// A view code is the default.
	p.a.PairInfo = func() (string, string) { return "https://192.0.2.10:7341", "" }
	if _, _, body := p.call(t, "POST", "/admin/v1/pair", `{"name":"wall"}`); !strings.Contains(body, `"scope":"view"`) {
		t.Errorf("default scope: %s", body)
	}
}

// The events stream lets the caller in once, before it starts: refused, it
// is a plain 403 with one audit line, and nothing streams.
func TestEventsRefusedBeforeTheStream(t *testing.T) {
	p := pagesRig(t)
	p.a.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network)
	}
	code, ctype, body := p.call(t, "GET", "/admin/v1/events", "")
	if code != 403 || ctype != "application/json" || strings.Contains(body, "event:") {
		t.Errorf("%d %s %s", code, ctype, body)
	}
	if l := p.lines(t); len(l) != 1 || l[0].Action != "GET /admin/v1/events" {
		t.Errorf("lines: %+v", l)
	}
}

// The status line counts every board but a revoked one, and of them the
// ones waiting, online and with a firmware update this build can install.
func TestSystemCounts(t *testing.T) {
	p := pagesRig(t)
	p.a.ConfigProblem = "config.json: made-up problem"
	code, _, body := p.call(t, "GET", "/admin/v1/system", "")
	var s diagsvc.System
	if err := json.Unmarshal([]byte(body), &s); err != nil || code != 200 || s.Version != "0.1.0" || s.Platform != "darwin/arm64" ||
		s.Install != "app" || s.Started.Nanosecond() != 0 || s.ConfigProblem != "config.json: made-up problem" || s.CPU == nil ||
		!s.CPU.Busy || s.Update.State != "none" || s.Ports.New != 2 {
		t.Fatalf("%d %s", code, body)
	}
	if b, _ := json.Marshal(p.a.SystemNow()); string(b)+"\n" != body {
		t.Errorf("SystemNow:\n%s\nroute:\n%s", b, body)
	}
}

// Each of these routes is a query or command on the management API's bus
// (TestAdminBusLocalOnly checks that all of it needs admin on Local).
func TestPagesOnTheBus(t *testing.T) {
	names := map[string]bool{}
	for _, m := range newRig(t).a.queries().Messages() {
		names[m.Name()] = true
	}
	for _, n := range []string{"GET /admin/v1/system", "GET /admin/v1/agents/{id}/restart", "POST /admin/v1/agents/{id}/restart",
		"POST /admin/v1/agents/restart-idle", "GET /admin/v1/mcp", "POST /admin/v1/mcp/tokens",
		"POST /admin/v1/mcp/tokens/{name}/{action}", "POST /admin/v1/pair", "GET /admin/v1/cpu", "POST /admin/v1/cpu/release",
		"POST /admin/v1/cpu/slow/{id}", "POST /admin/v1/cpu/full-speed/{id}", "GET /admin/v1/jobs", "GET /admin/v1/jobs/{id}",
		"GET /admin/v1/events"} {
		if !names[n] {
			t.Errorf("%s is not on the bus", n)
		}
	}
}

// A refused caller's body is never read: not the restart's options, not a
// new token's name, not a pairing request.
func TestPagesBodyUnreadWhenRefused(t *testing.T) {
	p := pagesRig(t)
	p.a.Caller = func(*http.Request) access.Caller {
		return access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network)
	}
	for _, path := range []string{"/admin/v1/agents/a1/restart", "/admin/v1/agents/restart-idle", "/admin/v1/mcp/tokens", "/admin/v1/pair"} {
		body := &countReader{r: bytes.NewReader([]byte(`{"force":true,"dry":true,"name":"laptop"}`))}
		w := httptest.NewRecorder()
		p.listener.ServeHTTP(w, httptest.NewRequest("POST", path, body))
		if w.Code != 403 || body.n != 0 {
			t.Errorf("%s: %d, %d bytes read", path, w.Code, body.n)
		}
	}
}

// Without restarts, a restart from this computer answers 501 before its
// body is read, as it did before the bus.
func TestRestartsOffBodyUnread(t *testing.T) {
	p := pagesRig(t)
	p.a.Restarter = nil
	for _, path := range []string{"/admin/v1/agents/a1/restart", "/admin/v1/agents/restart-idle"} {
		body := &countReader{r: bytes.NewReader([]byte(`{"force":true,"dry":true}`))}
		w := httptest.NewRecorder()
		p.listener.ServeHTTP(w, httptest.NewRequest("POST", path, body))
		if w.Code != 501 || body.n != 0 || !strings.Contains(w.Body.String(), "restarting agents isn't available here") {
			t.Errorf("%s: %d %s, %d bytes read", path, w.Code, w.Body.String(), body.n)
		}
	}
}

// Revoke keeps a token listed, revoked, and it stops working; remove
// forgets it. Revoke is never a remove.
func TestMCPTokenRevokeKeepsIt(t *testing.T) {
	p := pagesRig(t)
	_, _, body := p.call(t, "POST", "/admin/v1/mcp/tokens", `{"name":"laptop"}`)
	var made struct{ Token string }
	_ = json.Unmarshal([]byte(body), &made)
	if code, _, _ := p.call(t, "POST", "/admin/v1/mcp/tokens/laptop/revoke", ""); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	l := p.a.Tokens.List()
	if len(l) != 1 || l[0].Name != "laptop" || !l[0].Revoked {
		t.Fatalf("after revoke: %+v", l)
	}
	if _, _, list := p.call(t, "GET", "/admin/v1/mcp", ""); !strings.Contains(list, `"name":"laptop"`) || !strings.Contains(list, `"revoked":true`) {
		t.Errorf("list after revoke: %s", list)
	}
	if _, ok := p.a.Tokens.Check(made.Token); ok {
		t.Error("a revoked token still works")
	}
	if code, _, _ := p.call(t, "POST", "/admin/v1/mcp/tokens/laptop/remove", ""); code != 204 || len(p.a.Tokens.List()) != 0 {
		t.Errorf("remove: %d %+v", code, p.a.Tokens.List())
	}
}

// A token's and a pairing request's body is read up to 4096 bytes: a
// valid body of exactly 4096 bytes is taken, one byte more is cut off and
// so isn't valid JSON. An empty body is read as no fields.
func TestPageBodyLimit(t *testing.T) {
	p := pagesRig(t)
	pad := func(s string, size int) string { return s[:len(s)-1] + strings.Repeat(" ", size-len(s)) + "}" }
	for _, c := range []struct{ path, body string }{
		{"/admin/v1/mcp/tokens", `{"name":"laptop"}`},
		{"/admin/v1/pair", `{"name":"desk-panel"}`},
	} {
		if code, _, body := p.call(t, "POST", c.path, pad(c.body, 4097)); code != 400 || !strings.Contains(body, "the body is not valid JSON") {
			t.Errorf("%s, 4097 bytes: %d %s", c.path, code, body)
		}
		if code, _, body := p.call(t, "POST", c.path, pad(c.body, 4096)); code != 200 {
			t.Errorf("%s, 4096 bytes: %d %s", c.path, code, body)
		}
	}
	if code, _, body := p.call(t, "POST", "/admin/v1/mcp/tokens", ""); code != 400 || strings.Contains(body, "JSON") {
		t.Errorf("empty token body: %d %s", code, body)
	}
	if code, _, body := p.call(t, "POST", "/admin/v1/pair", ""); code != 400 || strings.Contains(body, "JSON") {
		t.Errorf("empty pairing body: %d %s", code, body)
	}
}

// A stream that ends stops following the jobs: nobody is left watching.
func TestEventsStreamStopsWatching(t *testing.T) {
	p := pagesRig(t)
	jobs := p.a.jobs.book()
	for i := 0; i < 3; i++ {
		if code, ctype, _ := p.call(t, "GET", "/admin/v1/events", ""); code != 200 || ctype != "text/event-stream" {
			t.Fatalf("stream: %d %s", code, ctype)
		}
	}
	if n := jobs.Watchers(); n != 0 {
		t.Errorf("%d watchers left after the streams ended", n)
	}
}

// The status line's board comes from the board's row as it is: offered
// only with an update, and the firmware status's state; the update's
// state and version come from the updater.
func TestStatusFactsFromTheRows(t *testing.T) {
	for _, c := range []struct {
		row  boarddesk.DeviceRow
		want string
	}{
		{boarddesk.DeviceRow{State: "approved", Online: true}, "{approved true false }"},
		{boarddesk.DeviceRow{State: "approved", Status: &boarddesk.FirmwareStatus{State: boarddesk.FwUpdate}}, "{approved false false update}"},
		{boarddesk.DeviceRow{State: "waiting", Status: &boarddesk.FirmwareStatus{State: boarddesk.FwLocal}, Update: &boarddesk.Pending{Version: "0.2.0"}}, "{waiting false true local}"},
	} {
		if got := fmt.Sprint(statusBoard(c.row)); got != c.want {
			t.Errorf("%+v: %s, want %s", c.row, got, c.want)
		}
	}
	p := pagesRig(t)
	p.a.Updater = &fakeUpdater{st: installer.State{State: updaterule.StateAvailable, Current: "0.1.0", Version: "0.2.0", Install: "app"}}
	_, _, body := p.call(t, "GET", "/admin/v1/system", "")
	if !strings.Contains(body, `"update":{"state":"available","version":"0.2.0"}`) {
		t.Errorf("system: %s", body)
	}
}
