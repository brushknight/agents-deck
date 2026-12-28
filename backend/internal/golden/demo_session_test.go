package golden

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/demo"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The demo deck, played for minutes of its own clock: what the web API,
// /v1/events, MCP and a board see of it, step by step, and what each
// action answers. It pins the demo deck's behaviour (its fleet, scripted
// activity and timings, and its answers) while the parts behind it move.
//
// The deck runs on the test's clock and chance. Within one move of the
// fleet every agent gets the same chance, so the order the store visits
// them in doesn't count. Times the store stamps from the wall clock show as
// "<now>".
func TestDemoSession(t *testing.T) {
	var b strings.Builder
	demoBusy(t, &b)
	demoSteady(t, &b)
	demoStill(t, &b)
	check(t, "demo-session.txt", tidy(tidyCost(b.String())))
}

// demoDeck is a server on a demo deck, with the transports the golden deck
// has, on a clock and a chance of its own.
type demoDeck struct {
	*deck
	demo   *demo.Demo
	clock  time.Time
	tick   int
	act    *board // a board with act scope, for commands
	boards int
}

// chance gives the same number to every draw of one move of the fleet,
// a new one each move.
type chance struct{ d *demoDeck }

func (c chance) Int63() int64 {
	v := (int64(c.d.tick)*2654435761 + 12345) % 2147483647
	return v << 32
}
func (chance) Seed(int64) {}

func newDemoDeck(t *testing.T, load func(*store.Store, func() time.Time) (*demo.Demo, error)) *demoDeck {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", dir)
	dd := &demoDeck{clock: t0}
	st := store.New(nil, "golden-mac", "0.0.0-golden")
	d, err := load(st, func() time.Time { return dd.clock })
	if err != nil {
		t.Fatal(err)
	}
	d.Rand = rand.New(chance{dd})
	d.Sleep = func(time.Duration) {}
	dd.demo = d
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "golden")
	if err != nil {
		t.Fatal(err)
	}
	reg := &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	toks := &devices.Tokens{Path: filepath.Join(dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	secret, _, err := toks.Create("chief", access.Admin)
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := links.Open("")
	pos, _ := agentmap.Open("", "")
	srv := &server.Server{Store: st, Deck: readdeck.New(st), Ctl: d, Static: fstest.MapFS{"settings.html": {Data: []byte("deck")}},
		WebSessions: httpserver.SessionsWith("golden-session", "golden-key"), LocalAddr: "127.0.0.1:7340", Hats: &hats.Book{Path: filepath.Join(dir, "config.json")},
		Devices: reg, CA: ca, Audit: &devices.Audit{Path: filepath.Join(dir, "audit.log")}, Tokens: toks,
		Projects: &fakeProjects{}, Traffic: traffic.New(time.Now), Links: lb, Positions: pos, AgentCalls: httpserver.AgentCalls}
	dd.deck = &deck{srv: srv, dir: dir, tokens: map[string]string{"chief": secret}}
	dd.act = dd.board(t, access.Act)
	return dd
}

// move plays the fleet for n moves.
func (dd *demoDeck) move(n int) {
	for range n {
		dd.tick++
		dd.clock = dd.clock.Add(3 * time.Second)
		dd.demo.Tick()
	}
}

// board pairs a new board with scope sc.
func (dd *demoDeck) board(t *testing.T, sc access.Scope) *board {
	t.Helper()
	dd.boards++
	deckEnd, boardEnd := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	s := decklink.NewSession(decklink.ServerDeck{S: dd.srv}, deckEnd, "golden-port")
	s.RecheckEvery, s.Debounce = 20*time.Millisecond, 10*time.Millisecond
	done := make(chan struct{})
	go func() { _ = s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); deckEnd.Close(); boardEnd.Close(); <-done })
	b := &board{t: t, conn: boardEnd}
	b.send(&linkpb.Frame{Body: &linkpb.Frame_Hello{Hello: &linkpb.Hello{Protocol: 1,
		BoardId: fmt.Sprintf("AA:BB:CC:00:11:%02d", dd.boards), Type: "oled-tile", Firmware: "1.0"}}})
	name := b.next().GetWelcome().GetDeviceName()
	b.name = name
	if err := dd.srv.Devices.Approve(name); err != nil {
		t.Fatal(err)
	}
	b.next() // welcome, approved (view)
	if sc != access.View {
		if err := dd.srv.Devices.SetScope(name, sc); err != nil {
			t.Fatal(err)
		}
		b.next()
	}
	return b
}

// costUsd is a cost in a JSON body. The demo adds to costs in small steps,
// and the sum's last digits depend on the CPU: arm64 fuses a multiply and
// an add, amd64 rounds between them.
var costUsd = regexp.MustCompile(`("costUsd": ?)(-?[0-9][0-9.eE+-]*)`)

// tidyCost shows every cost in s to the micro-dollar, the same on any CPU.
func tidyCost(s string) string {
	return costUsd.ReplaceAllStringFunc(s, func(m string) string {
		sub := costUsd.FindStringSubmatch(m)
		v, err := strconv.ParseFloat(sub[2], 64)
		if err != nil {
			return m
		}
		return sub[1] + strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
	})
}

// wallMs is a time in milliseconds in a board's frame, near the wall clock.
var wallMs = regexp.MustCompile(`"(\d{13})"`)

// sinceAny is how long an agent has had its status, in any layout.
var sinceAny = regexp.MustCompile(`"for": ?"[^"]*"`)

// unwall shows the wall clock's times in s as "<now>".
func unwall(s string) string {
	s = sinceAny.ReplaceAllString(masked(s), `"for":"<since>"`)
	now := time.Now().UnixMilli()
	return wallMs.ReplaceAllStringFunc(s, func(m string) string {
		ms, _ := strconv.ParseInt(strings.Trim(m, `"`), 10, 64)
		if d := now - ms; d > -86400000 && d < 86400000 {
			return `"<now>"`
		}
		return m
	})
}

// look is what every transport shows of the deck now: the state, the
// first frame of /v1/events, MCP's list_agents and a new board's snapshot.
func (dd *demoDeck) look(t *testing.T, b *strings.Builder, what string, all bool) {
	t.Helper()
	fmt.Fprintf(b, "\n## %s (move %d, %s)\n", what, dd.tick, dd.clock.Format(time.TimeOnly))
	state := dd.web("GET", "/v1/state", "")
	b.WriteString("GET /v1/state: " + unwall(string(stateOf(t, []byte(serverTime.ReplaceAllString(state.Body.String(), `"server":{"name":"golden-mac","version":"0.0.0-golden","time":"2026-01-12T09:30:00Z"}`))))))
	if !all {
		return
	}
	b.WriteString("GET /v1/events, the first frame: " + unwall(dd.firstEvent(t)) + "\n")
	text, _ := dd.mcp("chief", "", "list_agents", map[string]any{})
	var one bytes.Buffer
	if err := json.Compact(&one, []byte(text)); err != nil {
		t.Fatalf("list_agents: %v\n%s", err, text)
	}
	b.WriteString("MCP list_agents: " + unwall(one.String()) + "\n")
	v := dd.board(t, access.View)
	v.send(&linkpb.Frame{Body: &linkpb.Frame_Subscribe{Subscribe: &linkpb.Subscribe{Fields: 63}}})
	b.WriteString("Deck Link snapshot:\n")
	n := &ids{}
	for {
		f := v.next()
		b.WriteString("  " + unwall(frameLine(t, f, n)) + "\n")
		if f.GetSnapshotEnd() != nil || f.GetNotices() != nil {
			break
		}
	}
}

// firstEvent is the first frame /v1/events sends: the state.
func (dd *demoDeck) firstEvent(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("GET", "/v1/events", nil).WithContext(ctx)
	r.Host = "127.0.0.1:7340"
	r.Header.Set("Cookie", "agentsterm_session_7340=golden-session")
	r.Header.Set("X-Deck-Key", "golden-key")
	r.Header.Set("Origin", "http://127.0.0.1:7340")
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() { dd.handlers().LocalHandler().ServeHTTP(stream{http.Header{}, pw}, r); pw.Close(); close(done) }()
	defer func() { cancel(); pr.Close(); <-done }()
	rd := bufio.NewReader(pr)
	for {
		l, err := rd.ReadString('\n')
		if err != nil {
			t.Fatalf("/v1/events: %v", err)
		}
		if data, ok := strings.CutPrefix(strings.TrimSuffix(l, "\n"), "data: "); ok {
			return serverTime.ReplaceAllString(data, `"server":{"name":"golden-mac","version":"0.0.0-golden","time":"<now>"}`)
		}
	}
}

// do runs one action and writes what it answered.
func (dd *demoDeck) do(b *strings.Builder, what, answer string) {
	fmt.Fprintf(b, "move %3d %-44s %s\n", dd.tick, what+":", unwall(answer))
}

// web is an action on the web API: its status and body.
func (dd *demoDeck) webDo(b *strings.Builder, method, path, body string) {
	w := dd.web(method, path, body)
	dd.do(b, method+" "+path+" "+body, fmt.Sprintf("%d %s", w.Code, strings.TrimSpace(w.Body.String())))
}

// mcpDo is an action over MCP.
func (dd *demoDeck) mcpDo(b *strings.Builder, tool string, args map[string]any) {
	text, isErr := dd.mcp("chief", "", tool, args)
	a, _ := json.Marshal(args)
	res := "ok"
	if isErr {
		res = "error"
	}
	dd.do(b, "MCP "+tool+" "+string(a), res+": "+since.ReplaceAllString(strings.ReplaceAll(strings.TrimSpace(text), "\n", " / "), `"for":"<since>"`))
}

// linkDo is a command from the act board: the deck's reply.
func (dd *demoDeck) linkDo(t *testing.T, b *strings.Builder, f *linkpb.Frame) {
	t.Helper()
	what := frameLine(t, f, &ids{}) // before it is sent: the line has no seq
	dd.do(b, "Deck Link "+what, frameLine(t, dd.act.answer(dd.act.send(f)), &ids{}))
}

// waiting is the id of the question agent id waits on ("" when none).
func (dd *demoDeck) waiting(id string) string {
	if e, ok := dd.demo.St.Get(id); ok && e.A.Waiting != nil {
		return e.A.Waiting.ID
	}
	return ""
}

// restarted waits for agent id's restart to end, and writes how it ended.
func (dd *demoDeck) restarted(t *testing.T, b *strings.Builder, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for dd.demo.RestartStatus(id).Result == model.RestartStarted {
		if time.Now().After(deadline) {
			t.Fatalf("%s: the restart never ended", id)
		}
		time.Sleep(time.Millisecond)
	}
	r, _ := json.Marshal(dd.demo.RestartStatus(id))
	dd.do(b, "restart of "+id+" ended", string(r))
}

// demoBusy: the built-in fleet at work, and every kind of action on it.
func demoBusy(t *testing.T, b *strings.Builder) {
	dd := newDemoDeck(t, demo.LoadOn)
	b.WriteString("# The built-in fleet, busy\n")
	dd.look(t, b, "arrived", true)
	dd.move(5)
	dd.webDo(b, "POST", "/v1/agents/h0m3l4/answer", `{"promptId": "`+dd.waiting("h0m3l4")+`", "key": "1"}`)
	dd.webDo(b, "POST", "/v1/agents/h0m3l4/answer", `{"promptId": "p17", "key": "1"}`)
	dd.webDo(b, "POST", "/v1/agents/4uthfl/answer", `{"promptId": "`+dd.waiting("4uthfl")+`", "key": "9"}`)
	dd.look(t, b, "answered", false)
	dd.move(5)
	dd.linkDo(t, b, &linkpb.Frame{Body: &linkpb.Frame_Answer{Answer: &linkpb.Answer{AgentId: "4uthfl", PromptId: dd.waiting("4uthfl"), Key: "2"}}})
	dd.webDo(b, "POST", "/v1/agents/h4ptic/prompt", `{"text": "write the release notes"}`)
	dd.webDo(b, "POST", "/v1/agents/k3f9a2/prompt", `{"text": "and the changelog"}`)
	dd.webDo(b, "POST", "/v1/agents/k3f9a2/prompt", `{"text": "and the changelog", "mode": "type"}`)
	dd.webDo(b, "POST", "/v1/agents/t3st5a/prompt", `{"text": "stop, run the short tests", "mode": "interrupt"}`)
	dd.webDo(b, "POST", "/v1/agents/r3l34s/prompt", `{"text": "go on"}`)
	dd.webDo(b, "POST", "/v1/agents/nobody/prompt", `{"text": "go on"}`)
	dd.mcpDo(b, "send_prompt", map[string]any{"agent_id": "d0cs1t", "text": "tidy the docs folder"})
	dd.mcpDo(b, "send_prompt", map[string]any{"agent_id": "cl34nx", "text": "go on"})
	dd.look(t, b, "prompted", false)
	dd.move(10)
	dd.linkDo(t, b, &linkpb.Frame{Body: &linkpb.Frame_Interrupt{Interrupt: &linkpb.Interrupt{AgentId: "k8sn0d"}}})
	dd.webDo(b, "POST", "/v1/agents/d0cs1t/interrupt", "")
	dd.webDo(b, "POST", "/v1/agents/plug1n/focus", "")
	dd.linkDo(t, b, &linkpb.Frame{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: "fw0t4x"}}})
	dd.look(t, b, "interrupted and focused", true)
	dd.move(10)
	dd.mcpDo(b, "restart_agent", map[string]any{"agent_id": "d0cs1t"})
	dd.mcpDo(b, "restart_agent", map[string]any{"agent_id": "k3f9a2"})
	dd.mcpDo(b, "restart_agent", map[string]any{"agent_id": "nobody"})
	dd.mcpDo(b, "restart_idle_agents", map[string]any{"dry_run": true})
	dd.mcpDo(b, "restart_agent", map[string]any{"agent_id": "scr4tc"})
	dd.restarted(t, b, "scr4tc")
	dd.mcpDo(b, "restart_agent", map[string]any{"agent_id": "k3f9a2", "force": true})
	dd.restarted(t, b, "k3f9a2")
	dd.webDo(b, "POST", "/v1/restore", `{"ids": ["r3l34s", "k3f9a2", "nobody"]}`)
	dd.webDo(b, "POST", "/v1/restore", `{}`)
	dd.linkDo(t, b, &linkpb.Frame{Body: &linkpb.Frame_Resume{Resume: &linkpb.Resume{AgentId: "cl34nx"}}})
	dd.webDo(b, "POST", "/v1/agents/cl34nx/resume", "")
	dd.webDo(b, "POST", "/v1/agents/1nfr4t/dismiss", "")
	dd.webDo(b, "POST", "/v1/agents/1nfr4t/dismiss", "")
	dd.look(t, b, "restarted, restored, resumed and dismissed", true)
	for range 6 {
		dd.move(10)
		dd.look(t, b, "later", false)
	}
	dd.look(t, b, "after five minutes", true)
}

// demoSteady: a dataset that asks for a steady fleet.
func demoSteady(t *testing.T, b *strings.Builder) {
	dd := newDemoDeck(t, func(st *store.Store, now func() time.Time) (*demo.Demo, error) {
		return demo.LoadFileOn(st, filepath.Join("testdata", "demo-steady.json"), now)
	})
	b.WriteString("\n# A steady dataset\n")
	dd.look(t, b, "arrived", true)
	for range 4 {
		dd.move(10)
		dd.look(t, b, "later", false)
	}
	dd.webDo(b, "POST", "/v1/agents/st34dy/answer", `{"promptId": "`+dd.waiting("st34dy")+`", "key": "3"}`)
	dd.webDo(b, "POST", "/v1/agents/r3v1ew/prompt", `{"text": "look at the new test"}`)
	dd.mcpDo(b, "interrupt", map[string]any{"agent_id": "b0ard5"})
	dd.move(20)
	dd.look(t, b, "answered, prompted and interrupted", true)
}

// demoStill: the built-in fleet held still.
func demoStill(t *testing.T, b *strings.Builder) {
	dd := newDemoDeck(t, demo.LoadOn)
	dd.demo.Still = true
	b.WriteString("\n# The built-in fleet, still\n")
	dd.move(20)
	dd.look(t, b, "a minute on", true)
}
