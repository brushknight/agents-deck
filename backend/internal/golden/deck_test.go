// Package golden pins what the deck does today, from the outside: the
// /v1/state JSON, the audit line of every /v1 write over each transport
// (and of pairing, approval, the queue worker, the socket and /admin/v1),
// the scope every route and MCP tool needs, the status and sentence of the
// error paths, the bodies the API, MCP and Deck Link answer, and what each
// write changed. It speaks HTTP, Deck Link frames and MCP only, so it
// stays the same while the code behind it moves.
//
// The golden files are in testdata, one per transport. To write them again
// from what the code does now:
//
//	cd backend && go test ./internal/golden -update
//
// then read the diff: a change in a golden file is a change in behaviour,
// and the PR that makes it says why.
package golden

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mcp"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	petsrule "github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

var update = flag.Bool("update", false, "write the golden files in testdata from what the code does now")

// check compares got with testdata/name byte for byte (or writes it, with -update).
func check(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: run go test ./internal/golden -update to write it", err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")) // a checkout with CRLF (Windows)
	if bytes.Equal(got, want) {
		return
	}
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
			c := 0
			for c < len(gl) && c < len(wl) && gl[c] == wl[c] {
				c++
			}
			from := max(0, c-40)
			t.Fatalf("%s differs from what the code does now, first at line %d, column %d:\n got: …%s\nwant: …%s\n"+
				"If the change is meant, run go test ./internal/golden -update and explain the diff in the PR.",
				path, i+1, c+1, gl[from:min(len(gl), c+80)], wl[from:min(len(wl), c+80)])
		}
	}
}

// tidy drops the spaces at the ends of lines.
func tidy(s string) []byte {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return []byte(strings.Join(lines, "\n"))
}

// t0 is the fixture's clock: every time in it is t0 plus some minutes.
var t0 = time.Date(2026, 1, 12, 9, 0, 0, 0, time.UTC)

func at(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

func rank(n int) *int { return &n }

// fixture is the deck the goldens look at: made-up agents, one of each kind
// the state can describe, with fixed ids and times.
func fixture() []*sessions.Entry {
	ask := &model.Prompt{ID: "p1", Kind: "permission", Title: "run this command?", Detail: "make test", Context: "the tests changed",
		Options: []model.Option{{Key: "1", Label: "yes", Primary: true}, {Key: "2", Label: "no", Selected: true}}}
	return []*sessions.Entry{
		{A: model.Agent{ID: "k3f9a2", Slot: 0, Title: "checkout-api", Tool: "claude", Status: model.Idle, StatusSince: at(5),
			Cwd: "/work/shop/checkout", Folder: "checkout", Branch: "main", Model: "claude-model", ModelLabel: "Model", Effort: "high",
			LastPrompt: "fix the failing test", LastAnswer: "The test passes now.", LastAnswerAt: at(4),
			Tokens: model.Tokens{Input: 1200, Output: 300, CacheRead: 5000, CacheWrite: 700}, Context: model.Context{Used: 40000, Window: 200000},
			CostUSD: 0.42, Turns: 3, Focused: true, Attached: true, StartedAt: at(0), UpdatedAt: at(5), LastActive: at(4)},
			SessionID: "0b7c1a52-1111-4222-8333-944455556666", Account: "work", Rank: rank(70)},
		{A: model.Agent{ID: "m7q2xd", Slot: 1, Title: "billing", AITitle: "Refund rules", Tool: "claude", Status: model.Running, StatusSince: at(10),
			Cwd: "/work/shop/billing", Folder: "billing", Activity: &model.Activity{Tool: "Edit", Detail: "refund.go"},
			Subagents: []model.Subagent{{ID: "sa1", Title: "find the refund tests", Type: "Explore", Tool: "Grep"}},
			StartedAt: at(1), UpdatedAt: at(10)}, SessionID: "1c8d2b63-2222-4333-8444-a55566667777"},
		{A: model.Agent{ID: "p4w8ze", Slot: 2, Title: "docs-site", Tool: "claude", Status: model.Waiting, StatusSince: at(12),
			Cwd: "/work/docs", Folder: "docs", Waiting: ask, StartedAt: at(2), UpdatedAt: at(12)}, AttnHome: 3},
		{A: model.Agent{ID: "r5t1nb", Slot: 3, Title: "codex-cli", Tool: "codex", Status: model.Idle, StatusSince: at(8), Unseen: true,
			Cwd: "/work/tools", Folder: "tools", StartedAt: at(3), UpdatedAt: at(8)}, ProjectSet: true, ProjectID: "p2docs"},
		{A: model.Agent{ID: "h0m3l4", Slot: 4, Title: "old-task", Tool: "claude", Status: model.Exited, StatusSince: at(20), Resumable: true,
			Cwd: "/work/shop", Folder: "shop", StartedAt: at(0), UpdatedAt: at(20)}, Rank: rank(20)},
		{A: model.Agent{ID: "x9y8z7", Slot: 5, Title: "release", Tool: "claude", Status: model.Error, StatusSince: at(15),
			Error: &model.ErrInfo{Message: "the model is overloaded"}, Cwd: "/work/release", Folder: "release", StartedAt: at(0), UpdatedAt: at(15)}},
		{A: model.Agent{ID: "l0st01", Slot: 6, Title: "shell", Tool: "shell", Status: model.Exited, StatusSince: at(30), Lost: true,
			Cwd: "/work", Folder: "work", StartedAt: at(0), UpdatedAt: at(30)}},
		{A: model.Agent{ID: "e1x2t3", Slot: 9, Title: "by hand", Tool: "claude", Status: model.Idle, StatusSince: at(6), External: true,
			Cwd: "/work/notes", Folder: "notes", StartedAt: at(0), UpdatedAt: at(6)}},
		{A: model.Agent{ID: "o4r5c6", Slot: 10, Title: "in orca", Tool: "claude", Status: model.Idle, StatusSince: at(7), External: true, App: "orca",
			Cwd: "/work/shop/web", Folder: "web", StartedAt: at(0), UpdatedAt: at(7)}},
	}
}

// Ids of the fixture, by what they are.
const (
	idle     = "k3f9a2"
	busy     = "m7q2xd"
	asking   = "p4w8ze"
	codex    = "r5t1nb"
	exited   = "h0m3l4"
	lost     = "l0st01"
	byHand   = "e1x2t3"
	inOrca   = "o4r5c6"
	nobody   = "zz9zz9"
	eggReady = idle
)

var projects = map[string]*model.Project{"p1shop": {ID: "p1shop", Name: "shop"}, "p2docs": {ID: "p2docs", Name: "docs"}}

// hooks are the deck read model's sources, as the service sets them, with
// fixed answers.
func hooks(st *readdeck.Model) {
	st.Hats = readdeck.HatFunc(func(cwd string) *model.Hat {
		if strings.HasPrefix(cwd, "/work/shop") {
			return &model.Hat{Shape: "cap", Color: "teal", Auto: true}
		}
		return nil
	})
	st.Accounts = readdeck.AccountFunc(func(name, _ string) *model.Account {
		if name == "" {
			name = "personal"
		}
		return &model.Account{Name: name, Color: "yellow"}
	})
	st.Projects = readdeck.ProjectFunc(func(cwd string) (*model.Project, string) {
		if strings.HasPrefix(cwd, "/work/shop") {
			return projects["p1shop"], "/work/shop"
		}
		return nil, ""
	})
	st.ProjectByID = readdeck.ProjectByIDFunc(func(id string) *model.Project { return projects[id] })
	st.Slow = readdeck.SlowFunc(func() (map[string]string, map[string]float64) {
		return map[string]string{busy: "guard"}, map[string]float64{busy: 41.5}
	})
	st.Pets = readdeck.PetFunc(func(a model.Agent) *model.Pet {
		if a.ID == eggReady {
			return &model.Pet{Stage: "egg", Ate: 5000, NextAt: 4000, Hearts: 2, Mood: "fed", Ready: true}
		}
		if a.ID == busy {
			return &model.Pet{Name: "Pip", Stage: "kid", Level: 5, Ate: 120000, LevelFrom: 100000, NextAt: 150000, Hearts: 3, Mood: "hungry",
				Hat: &model.PetHat{Shape: "beanie", Color: "pink"}, HatchedAt: at(1)}
		}
		return nil
	})
	st.Limits = readdeck.LimitsFunc(func() []model.Limits {
		return []model.Limits{{Tool: "claude", Account: "work", Plan: "max", Level: "out", AsOf: at(9), Source: "statusline",
			Windows: []model.LimitWindow{{ID: "seven_day", Label: "week", Minutes: 10080, Used: 100, ResetsAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), Level: "out", Hit: true},
				{ID: "five_hour", Label: "5 hours", Minutes: 300, Level: "ok", Reset: true, Hidden: true},
				{ID: "model_week:fable", Label: "Fable week", Model: "fable", Used: 85, ResetsAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), Level: "near", Reset: true}}}}
	})
	st.Notices = notices{{Kind: "telegram_approval", Count: 1, Since: at(11)}}
	st.Machine = readdeck.MachineFunc(func() string { return "golden-mac" })
	st.Remote = readdeck.RemoteFunc(func() []model.Agent {
		return []model.Agent{{ID: "w2e4r6@attic", Title: "far away", Tool: "claude", Status: model.Idle, StatusSince: at(3),
			Machine: "attic", MachineTag: "attic", Reachable: false, StartedAt: at(0), UpdatedAt: at(3), Rank: 50}}
	})
	st.StuckAfter = readdeck.StuckAfterFunc(func() time.Duration { return 30 * time.Minute })
}

type notices []model.Notice

func (n notices) Notices() []model.Notice { return n }

// deck is a server on the fixture, with every part a transport reaches.
type deck struct {
	srv    *server.Server
	lis    *listeners.Handlers // the listeners' handlers (handlers)
	ctl    *fakeCtl
	dir    string
	certs  map[string]*x509.Certificate // network devices' certificates, by name
	tokens map[string]string            // MCP token secrets, by token name
	pulses <-chan traffic.Event
}

// Network devices and MCP tokens, one per scope.
var (
	deviceOf = map[access.Scope]string{access.View: "desk-viewer", access.Act: "desk-panel", access.Admin: "desk-boss"}
	tokenOf  = map[access.Scope]string{access.View: "looker", access.Act: "doer", access.Admin: "chief"}
	scopes   = []access.Scope{access.View, access.Act, access.Admin}
)

// newDeck builds the deck in its own data folder. With fromFile, the agents
// are read back from agents.json, so their times stay the fixture's (the
// store stamps the clock on agents it adds).
func newDeck(t *testing.T, fromFile bool) *deck {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", dir)
	var st *store.Store
	if fromFile {
		b, err := json.Marshal(fixture())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "agents.json")
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		st = store.New(filestore.AgentFile{Path: path}, "golden-mac", "0.0.0-golden")
		st.Load()
	} else {
		st = store.New(nil, "golden-mac", "0.0.0-golden")
		for _, e := range fixture() {
			slot := e.A.Slot
			st.Add(e)
			st.Place(e.A.ID, slot)
		}
	}
	view := readdeck.New(st)
	hooks(view)
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "golden")
	if err != nil {
		t.Fatal(err)
	}
	reg := &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	d := &deck{dir: dir, certs: map[string]*x509.Certificate{}, tokens: map[string]string{}}
	for _, sc := range scopes {
		name := deviceOf[sc]
		cert, _, _, err := ca.NewDeviceKey(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := reg.AddNetwork(name, sc, pki.SerialHex(cert), pki.Fingerprint(cert.Raw)); err != nil {
			t.Fatal(err)
		}
		d.certs[name] = cert
	}
	toks := &devices.Tokens{Path: filepath.Join(dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	for _, sc := range scopes {
		secret, _, err := toks.Create(tokenOf[sc], sc)
		if err != nil {
			t.Fatal(err)
		}
		d.tokens[tokenOf[sc]] = secret
	}
	lb, _ := links.Open("")
	pos, _ := agentmap.Open("", "")
	q := queue.Open(filepath.Join(dir, "prompt-queue.json"), filestore.JSON{})
	view.Queued = readdeck.QueuedFunc(q.Agents)
	tl := traffic.New(time.Now)
	d.ctl = &fakeCtl{st: st}
	d.srv = &server.Server{Store: st, Deck: view, Ctl: d.ctl, Static: fstest.MapFS{"settings.html": {Data: []byte("deck")}},
		WebSessions: httpserver.SessionsWith("golden-session", "golden-key"), LocalAddr: "127.0.0.1:7340", Hats: &hats.Book{Path: filepath.Join(dir, "config.json")},
		Pets: d.ctl, Devices: reg, CA: ca, Audit: &devices.Audit{Path: filepath.Join(dir, "audit.log")}, Tokens: toks,
		Queue: q, Projects: &fakeProjects{}, Traffic: tl, Links: lb, Positions: pos, AgentCalls: httpserver.AgentCalls}
	pulses, stop := notifier.Subscribe(d.srv.Notifier(), notifier.Traffic)
	t.Cleanup(stop)
	d.pulses = pulses
	return d
}

// ---- the transports ----------------------------------------------------------

// device runs one request on the network listener as a paired device ("" for
// none), as the TLS layer hands it over after checking the certificate.
func (d *deck) device(name, method, path, body string) *httptest.ResponseRecorder {
	return d.serveDevice(name, httptest.NewRequest(method, path, strings.NewReader(body)))
}

func (d *deck) serveDevice(name string, r *http.Request) *httptest.ResponseRecorder {
	if name != "" {
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{d.certs[name]}}}
	}
	w := httptest.NewRecorder()
	d.handlers().DeviceHandler().ServeHTTP(w, r)
	return w
}

// web runs one request on the loopback dashboard with its session cookie
// and the same origin, as the page does.
func (d *deck) web(method, path, body string) *httptest.ResponseRecorder {
	return d.webWith(method, path, body, map[string]string{"Cookie": "agentsterm_session_7340=golden-session", "X-Deck-Key": "golden-key", "Origin": "http://127.0.0.1:7340"})
}

func (d *deck) webWith(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7340"
	for k, v := range hdr {
		if k == "Host" {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	d.handlers().LocalHandler().ServeHTTP(w, r)
	return w
}

// local runs one request on the unix socket's handler (agentctl, hooks).
func (d *deck) local(method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	d.handlers().UnixHandler(d.ctl).ServeHTTP(w, r)
	return w
}

// mcp calls one MCP tool with a token: over the loopback listener's /mcp,
// or with agent set, over the socket's /local/mcp as that agent (agentctl
// mcp). It returns the tool's text and whether it is an error.
func (d *deck) mcp(token, agent, tool string, args map[string]any) (string, bool) {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	hdr := map[string]string{"Authorization": "Bearer " + d.tokens[token], "Content-Type": "application/json"}
	var w *httptest.ResponseRecorder
	if agent != "" {
		hdr[mcp.AgentHeader] = agent
		w = d.local("POST", "/local/mcp", string(b), hdr)
	} else {
		w = d.webWith("POST", "/mcp", string(b), hdr)
	}
	var out struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *struct{ Message string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		return fmt.Sprintf("HTTP %d %s", w.Code, strings.TrimSpace(w.Body.String())), true
	}
	if out.Error != nil {
		return "rpc error: " + out.Error.Message, true
	}
	if len(out.Result.Content) == 0 {
		return "", out.Result.IsError
	}
	return out.Result.Content[0].Text, out.Result.IsError
}

// ---- what an action left behind -------------------------------------------------

var auditTime = regexp.MustCompile(`^\{"time":"[^"]*",`)

// trail is what the last actions wrote to the audit log (without the
// wall-clock time) and the traffic they recorded, as lines; it forgets them.
func (d *deck) trail(t *testing.T, ids *ids) []string {
	t.Helper()
	var out []string
	b, err := os.ReadFile(d.srv.Audit.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, "audit   "+ids.name(auditTime.ReplaceAllString(l, "{")))
		}
	}
	_ = os.Remove(d.srv.Audit.Path)
	for {
		select {
		case e := <-d.pulses:
			out = append(out, "traffic "+e.From+" -> "+e.To)
		default:
			return out
		}
	}
}

// ids names the queue's random ids in the order they appear, so the goldens
// don't change with them.
type ids struct{ seen []string }

var (
	queueID      = regexp.MustCompile(`\b(queued|cancelled) (q[a-z0-9]{6})\b`)
	queueIDField = regexp.MustCompile(`"queue_id":"q[a-z0-9]{6}"`)
)

func (n *ids) add(id string) string {
	for i, s := range n.seen {
		if s == id {
			return fmt.Sprintf("<queued-%d>", i+1)
		}
	}
	n.seen = append(n.seen, id)
	return fmt.Sprintf("<queued-%d>", len(n.seen))
}

func (n *ids) name(s string) string {
	for _, id := range n.seen {
		s = strings.ReplaceAll(s, id, n.add(id))
	}
	s = queueID.ReplaceAllStringFunc(s, func(m string) string {
		verb, id, _ := strings.Cut(m, " ")
		return verb + " " + n.add(id)
	})
	return queueIDField.ReplaceAllStringFunc(s, func(m string) string {
		id := strings.TrimSuffix(strings.TrimPrefix(m, `"queue_id":"`), `"`)
		return `"queue_id":"` + n.add(id) + `"`
	})
}

// bodyName is the name of a Deck Link frame's body, as link.proto writes it ("certIssued").
func bodyName(f *linkpb.Frame) string {
	m := f.ProtoReflect()
	if fd := m.WhichOneof(m.Descriptor().Oneofs().ByName("body")); fd != nil {
		return fd.JSONName()
	}
	return "none"
}

// body is an answer's body on one line.
func body(b []byte) string { return strings.TrimSpace(string(b)) }

// sorted is the map's keys in order.
func sorted[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---- fakes -------------------------------------------------------------------

// fakeCtl is the daemon behind the API: it answers from the store, the way
// the daemon's rules do, with the daemon's sentences, and changes nothing
// (but Create), so the order of the cases doesn't matter.
type fakeCtl struct{ st *store.Store }

func (f *fakeCtl) get(id string) (model.Agent, error) {
	e, ok := f.st.Get(id)
	if !ok {
		return model.Agent{}, apperrors.ErrAgentNotFound
	}
	return e.A, nil
}

func (f *fakeCtl) Answer(id, promptID, key string) error {
	a, err := f.get(id)
	if err != nil {
		return err
	}
	_, err = agent.CheckAnswer(a.Status, a.Waiting, promptID, key) // the deck's rule (domain/agent)
	return err
}

func (f *fakeCtl) Focus(id string) error     { _, err := f.get(id); return err }
func (f *fakeCtl) Interrupt(id string) error { _, err := f.get(id); return err }
func (f *fakeCtl) Dismiss(id string) error   { _, err := f.get(id); return err }
func (f *fakeCtl) Resume(id string) error {
	a, err := f.get(id)
	if err == nil && a.Status != model.Exited {
		err = errors.New("agent is still running") // daemon/resume.go
	}
	return err
}

func (f *fakeCtl) Prompt(id, text string, interrupt bool) error {
	how := prompt.Now
	if interrupt {
		how = prompt.Interrupt
	}
	return f.take(id, how)
}

func (f *fakeCtl) Type(id, text string) error { return f.take(id, prompt.Type) }

// take asks the deck's prompt rule (domain/agent), with what the daemon
// tells it: Claude and agents in an app have a status to trust, and a
// session started outside the deck and not in an app is read-only.
func (f *fakeCtl) take(id string, how prompt.SendMode) error {
	a, err := f.get(id)
	if err != nil {
		return err
	}
	inApp := a.App != ""
	_, err = agent.CanTakePrompt(agent.Target{Status: a.Status, Tool: a.Tool,
		Trusted: a.Tool == "claude" || inApp, ReadOnly: a.External && !inApp}, how)
	return err
}

func (f *fakeCtl) Hatch(id string) error {
	if id != eggReady {
		return petsrule.ErrNotReady
	}
	return nil
}

func (f *fakeCtl) RestoreJSON(ids []string) any {
	if len(ids) == 0 {
		ids = []string{lost}
	}
	out := []map[string]string{}
	for _, id := range ids {
		out = append(out, map[string]string{"id": id, "action": "relaunched"})
	}
	return out
}

func (f *fakeCtl) Handoff(id, account string) (string, error) {
	if _, err := f.get(id); err != nil {
		return "", err
	}
	if account != "personal" {
		return "", fmt.Errorf("no account named %q", account) // daemon/accounts.go
	}
	return id, nil
}

func (f *fakeCtl) LiveJSON() any {
	return []map[string]any{{"sessionId": "5e551011-aaaa-4bbb-8ccc-dddddddddddd", "title": "notes", "cwd": "/work/notes", "folder": "notes",
		"started": at(0), "onBoard": false, "background": false}}
}

func (f *fakeCtl) AddLive(session string, slot int) error {
	if session != "5e551011-aaaa-4bbb-8ccc-dddddddddddd" {
		return apperrors.ErrAgentNotFound // daemon/live.go
	}
	return nil
}

func (f *fakeCtl) Create(o controller.CreateOpts) (string, error) {
	if o.Dir == "" {
		return "", errors.New("dir required") // daemon/daemon.go
	}
	f.st.Add(&sessions.Entry{A: model.Agent{ID: "n3w0n3", Title: "new", Tool: o.Tool, Status: model.Idle, Cwd: o.Dir}})
	return "n3w0n3", nil
}

func (f *fakeCtl) WaitReady(string, time.Duration) error { return nil }

func (f *fakeCtl) Restart(id string, force, dry bool) model.RestartResult {
	e, ok := f.st.Get(id)
	if !ok {
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}
	}
	switch why := agent.CanRestart(e.Restartable(), force, true); { // the deck's rule (domain/agent)
	case why == agent.NoSession:
		return model.RestartResult{ID: id, Title: e.A.Title, Result: model.RestartFailed, Reason: why}
	case why != "":
		return model.RestartResult{ID: id, Title: e.A.Title, Result: model.RestartSkipped, Reason: why}
	}
	return model.RestartResult{ID: id, Title: e.A.Title, Result: model.RestartStarted}
}

func (f *fakeCtl) RestartIdle(dry bool) []model.RestartResult {
	return []model.RestartResult{f.Restart(idle, false, dry), f.Restart(busy, false, dry)}
}

// The socket's extras (LocalController).
func (f *fakeCtl) Hook(string, []byte) error                            { return nil }
func (f *fakeCtl) ResumeSession(string, string, string) (string, error) { return "n3w0n3", nil }
func (f *fakeCtl) HistoryJSON() any                                     { return []any{} }

// fakeProjects is the project list: shop and docs.
type fakeProjects struct{}

func (fakeProjects) ListProjects() []controller.ProjectInfo {
	return []controller.ProjectInfo{{ID: "p1shop", Name: "shop", Folders: []string{"/work/shop"}}, {ID: "p2docs", Name: "docs", Folders: []string{"/work/docs"}}}
}

func (fakeProjects) CreateProject(p controller.ProjectInfo) (controller.ProjectInfo, error) {
	if strings.EqualFold(p.Name, "shop") {
		return controller.ProjectInfo{}, errors.New("there is a project called shop already") // admin/projects.go
	}
	p.ID = "p3new"
	return p, nil
}

func (f fakeProjects) ChangeProject(project string, c controller.ProjectChange) (controller.ProjectInfo, error) {
	for _, p := range f.ListProjects() {
		if p.ID == project || strings.EqualFold(p.Name, project) {
			if c.Name != nil {
				p.Name = *c.Name
			}
			return p, nil
		}
	}
	return controller.ProjectInfo{}, errors.New("no project called " + project) // admin/projects.go
}

func (f fakeProjects) RemoveProject(project string) error {
	_, err := f.ChangeProject(project, controller.ProjectChange{})
	return err
}

func (f fakeProjects) StartInProject(project string, o controller.ProjectStartOpts) (controller.ProjectStartedAgent, error) {
	if _, err := f.ChangeProject(project, controller.ProjectChange{}); err != nil {
		return controller.ProjectStartedAgent{}, err
	}
	return controller.ProjectStartedAgent{ID: "n3w0n3", Project: project, Folder: "/work/shop", Tool: "claude"}, nil
}

func (f fakeProjects) FindProject(project string) (controller.ProjectInfo, bool) {
	for _, p := range f.ListProjects() {
		if strings.EqualFold(p.Name, project) || p.ID == project {
			return p, true
		}
	}
	return controller.ProjectInfo{}, false
}

// pathOf fills a route pattern's wildcards with the fixture's names.
func pathOf(pattern string) string {
	return strings.NewReplacer("{id}", idle, "{qid}", "q0none", "{session}", "5e551011-aaaa-4bbb-8ccc-dddddddddddd",
		"{a}", idle, "{b}", busy).Replace(pattern)
}

// ensure the fake does what the server asks of it.
var (
	_ controller.LocalController = (*fakeCtl)(nil)
	_ controller.Prompter        = (*fakeCtl)(nil)
	_ controller.Typer           = (*fakeCtl)(nil)
	_ controller.Hatcher         = (*fakeCtl)(nil)
	_ controller.Restorer        = (*fakeCtl)(nil)
	_ controller.Handoffer       = (*fakeCtl)(nil)
	_ controller.Watcher         = (*fakeCtl)(nil)
	_ controller.Starter         = (*fakeCtl)(nil)
	_ controller.Restarter       = (*fakeCtl)(nil)
	_ controller.ProjectBook     = fakeProjects{}
)

// handlers are the listeners' handlers of d's server, as the app builds
// them: one set per deck, so a login code the socket issues is good on the
// dashboard.
func (d *deck) handlers() *listeners.Handlers {
	if d.lis == nil {
		d.lis = &listeners.Handlers{Server: d.srv}
	}
	return d.lis
}
