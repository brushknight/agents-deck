package agent

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// fakeServer is the deck's tmux server in memory: what runs, and every call
// in order.
type fakeServer struct {
	mu    sync.Mutex
	alive map[string]bool
	up    bool
	calls []string
	argv  map[string][]string // the last argv each session was started with
}

func newFakeServer() *fakeServer {
	return &fakeServer{alive: map[string]bool{}, argv: map[string][]string{}}
}

func (f *fakeServer) note(s string) { f.calls = append(f.calls, s) }

func (f *fakeServer) Start(name, dir string, env, argv []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("start " + name)
	f.alive[name], f.up, f.argv[name] = true, true, argv
	return nil
}
func (f *fakeServer) Has(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.alive[name]
}
func (f *fakeServer) PanePID(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.alive[name] {
		return 99999
	}
	return 0
}
func (f *fakeServer) Send(name, literal string, keys ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("send " + name + " " + literal)
	return nil
}
func (f *fakeServer) Kill(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.note("kill " + name)
	delete(f.alive, name)
	return nil
}
func (f *fakeServer) Alive(int) bool { return false }
func (f *fakeServer) Sessions() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]bool{}
	for k, v := range f.alive {
		out[k] = v
	}
	return out
}
func (f *fakeServer) Running() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.up }
func (f *fakeServer) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// fakeAccounts are two made-up Claude accounts.
type fakeAccounts struct{ copied []string }

var (
	acctHome = launcher.Account{Name: "home", Dir: "/made-up/home"}
	acctWork = launcher.Account{Name: "work", Dir: "/made-up/work"}
)

func (*fakeAccounts) Find(name string) (launcher.Account, bool) {
	switch name {
	case "home":
		return acctHome, true
	case "work":
		return acctWork, true
	}
	return launcher.Account{}, false
}
func (*fakeAccounts) Default() launcher.Account       { return acctHome }
func (*fakeAccounts) InUse() bool                     { return true }
func (*fakeAccounts) Same(a, b launcher.Account) bool { return a.Dir == b.Dir }
func (f *fakeAccounts) CopySession(tr string, from, to launcher.Account) (string, error) {
	f.copied = append(f.copied, from.Name+" -> "+to.Name)
	return strings.Replace(tr, from.Dir, to.Dir, 1), nil
}

// accountCommands starts Claude as standInCommands does, naming the account.
type accountCommands struct{ standInCommands }

func (c accountCommands) Claude(title string, acc launcher.Account, session []string) []string {
	return c.Login(append([]string{"CLAUDE_CONFIG_DIR=" + acc.Dir, "claude"}, session...))
}
func (accountCommands) AccountOf(account, transcript string) launcher.Account {
	if account == "work" {
		return acctWork
	}
	return acctHome
}

func newLifecycle(t *testing.T) (*Lifecycle, *fakeServer, *fakeAccounts) {
	t.Helper()
	srv, acc := newFakeServer(), &fakeAccounts{}
	st := store.New(nil, "made-up", "0")
	return &Lifecycle{Store: st, Locks: &agentlock.Locks{}, Server: srv, Commands: accountCommands{}, Accounts: acc,
		State: func() model.State { return model.State{} }, Now: time.Now,
		Watched: func(store.Entry) error { return errWatched }}, srv, acc
}

// Restore brings back every agent lost with the server, each its own way:
// Claude on its conversation, a shell fresh in its folder, a simulated
// agent dropped. None is left lost, and each runs in its own session.
func TestRestoreBringsBackEveryLostAgent(t *testing.T) {
	l, srv, _ := newLifecycle(t)
	dir := t.TempDir()
	l.Store.Add(&store.Entry{Session: store.Tmux("a-c1aude"), SessionID: sessA, Account: "work",
		A: model.Agent{ID: "c1aude", Title: "made-up claude", Tool: "claude", Status: model.Exited, Cwd: dir, Lost: true}})
	l.Store.Add(&store.Entry{Session: store.Tmux("a-she11a"), A: model.Agent{ID: "she11a", Tool: "shell", Status: model.Exited, Cwd: dir, Lost: true}})
	l.Store.Add(&store.Entry{Session: store.Tmux("a-codexb"), A: model.Agent{ID: "codexb", Tool: "codex", Status: model.Exited, Cwd: dir, Lost: true}})
	l.Store.Add(&store.Entry{Session: store.Tmux("a-sim001"), Sim: true, A: model.Agent{ID: "sim001", Tool: "claude", Status: model.Exited, Cwd: dir, Lost: true}})
	l.Store.Add(&store.Entry{Session: store.Tmux("a-fine01"), A: model.Agent{ID: "fine01", Tool: "shell", Status: model.Idle, Cwd: dir}})

	got := map[string]string{}
	for _, r := range l.Restore() {
		got[r.ID] = r.Action + r.Error
	}
	want := map[string]string{"c1aude": "resumed", "she11a": "relaunched", "codexb": "relaunched", "sim001": "removed"}
	if len(got) != len(want) {
		t.Fatalf("results %v, want %v", got, want)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
	}
	for _, id := range []string{"c1aude", "she11a", "codexb"} {
		e, _ := l.Store.Get(id)
		if e.A.Lost || !srv.Has("a-"+id) {
			t.Errorf("%s: lost %v, running %v", id, e.A.Lost, srv.Has("a-"+id))
		}
	}
	if _, ok := l.Store.Get("sim001"); ok {
		t.Error("the simulated agent is still on the deck")
	}
	if c := strings.Join(srv.argv["a-c1aude"], " "); !strings.Contains(c, "'CLAUDE_CONFIG_DIR=/made-up/work' 'claude' '--resume' '"+sessA+"'") {
		t.Errorf("claude started with %q", c)
	}
	if c := strings.Join(srv.argv["a-she11a"], " "); !strings.HasSuffix(c, "exec '/bin/sh'") {
		t.Errorf("shell started with %q", c)
	}
	if e, _ := l.Store.Get("she11a"); e.A.Status != model.Idle {
		t.Errorf("a shell waits at its prompt: %s", e.A.Status)
	}
	if e, _ := l.Store.Get("codexb"); e.A.Status != model.Running {
		t.Errorf("codex runs until it exits: %s", e.A.Status)
	}
	if srv.Has("a-fine01") {
		t.Error("an agent that wasn't lost was started")
	}
	res := l.Restore("fine01", "nosuch", "fine01")
	if len(res) != 2 || res[0].Error != "not lost with the tmux server" || res[1].Error != "no such agent" {
		t.Errorf("restore by id: %+v", res)
	}
}

// Agents alive before the deck stopped and gone with the server are lost;
// one that had ended, one still running and a simulated one are not.
func TestAdoptMarksAgentsLostWithTheServer(t *testing.T) {
	l, _, _ := newLifecycle(t)
	l.Store.Add(&store.Entry{Session: store.Tmux("a-gone01"), A: model.Agent{ID: "gone01", Tool: "shell", Status: model.Idle}})
	l.Store.Add(&store.Entry{Session: store.Tmux("a-ended1"), A: model.Agent{ID: "ended1", Tool: "shell", Status: model.Exited}})
	l.Store.Add(&store.Entry{Session: store.Tmux("a-sim002"), Sim: true, A: model.Agent{ID: "sim002", Tool: "claude", Status: model.Idle}})
	l.Adopt()
	for id, lost := range map[string]bool{"gone01": true, "ended1": false, "sim002": false} {
		if e, _ := l.Store.Get(id); e.A.Lost != lost || e.A.Status != model.Exited {
			t.Errorf("%s: lost %v status %s, want lost %v and exited", id, e.A.Lost, e.A.Status, lost)
		}
	}
	// With the server still up, an agent gone from it quit by itself.
	l2, srv2, _ := newLifecycle(t)
	srv2.up = true
	l2.Store.Add(&store.Entry{Session: store.Tmux("a-quit01"), A: model.Agent{ID: "quit01", Tool: "shell", Status: model.Idle}})
	l2.Adopt()
	if e, _ := l2.Store.Get("quit01"); e.A.Lost {
		t.Error("an agent that quit with the server up is lost")
	}
}

// Hand over stops the agent's own session, copies the conversation into the
// other account, and starts Claude again in that same session on it; the
// screens hear of it.
func TestHandoffStopsAndStartsTheSameSession(t *testing.T) {
	l, srv, acc := newLifecycle(t)
	dir := t.TempDir()
	tr := "/made-up/work/projects/-made-up/" + sessA + ".jsonl"
	l.Store.Add(&store.Entry{Session: store.Tmux("pane-of-h4nd01"), SessionID: sessA, Account: "work", Transcript: tr,
		A: model.Agent{ID: "h4nd01", Tool: "claude", Status: model.Error, Cwd: dir}})
	srv.Start("pane-of-h4nd01", dir, nil, nil)
	srv.Start("pane-of-other", dir, nil, nil)
	ticks, stop := l.Store.Subscribe()
	defer stop()
	select {
	case <-ticks:
	default:
	}
	if _, err := l.Handoff("h4nd01", "work"); err == nil {
		t.Error("handed over to its own account")
	}
	got, err := l.Handoff("h4nd01", "home")
	if err != nil || got != "h4nd01" {
		t.Fatalf("handoff: %q, %v", got, err)
	}
	select {
	case <-ticks:
	default:
		t.Error("the screens never heard of the hand over")
	}
	if log := strings.Join(srv.log(), ", "); log != "start pane-of-h4nd01, start pane-of-other, kill pane-of-h4nd01, start pane-of-h4nd01" {
		t.Errorf("tmux: %s", log)
	}
	if !srv.Has("pane-of-other") {
		t.Error("another agent's session was stopped")
	}
	if c := strings.Join(srv.argv["pane-of-h4nd01"], " "); !strings.Contains(c, "'CLAUDE_CONFIG_DIR=/made-up/home' 'claude' '--resume' '"+sessA+"'") {
		t.Errorf("started with %q", c)
	}
	e, _ := l.Store.Get("h4nd01")
	if e.Account != "home" || e.Transcript != "/made-up/home/projects/-made-up/"+sessA+".jsonl" || e.A.Status != model.Starting {
		t.Errorf("after: account %q transcript %q status %s", e.Account, e.Transcript, e.A.Status)
	}
	if strings.Join(acc.copied, ",") != "work -> home" {
		t.Errorf("copied %v", acc.copied)
	}
}

// A session handed over from a terminal the deck doesn't run starts as a
// new agent; its last prompt is shown redacted, as every agent's is.
func TestHandoffOfAWatchedSessionStartsANewAgent(t *testing.T) {
	l, srv, _ := newLifecycle(t)
	dir := t.TempDir()
	secret := "export ANTHROPIC_API_KEY=sk-ant-api03-" + strings.Repeat("x", 40)
	l.Store.Add(&store.Entry{External: true, SessionID: sessA, Account: "work", Transcript: "/made-up/work/projects/-p/" + sessA + ".jsonl",
		A: model.Agent{ID: "w4tch1", Title: "by hand", Tool: "claude", Status: model.Idle, Cwd: dir, External: true}})
	l.Store.Update("w4tch1", func(e *store.Entry) bool { e.A.LastPrompt = secret; return true })
	id, err := l.Handoff("w4tch1", "home")
	if err != nil || id == "w4tch1" {
		t.Fatalf("handoff: %q, %v", id, err)
	}
	e, _ := l.Store.Get(id)
	if strings.Contains(e.A.LastPrompt, "sk-ant-api03") || e.A.Title != "by hand" || e.Account != "home" || !srv.Has(e.TmuxName) {
		t.Errorf("new agent: %+v, account %q", e.A, e.Account)
	}
}

// A restart's outcome is audited once: a refusal at once, a restart when it
// is done.
func TestRestartAuditsEachOutcomeOnce(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	var mu sync.Mutex
	var audited []string
	d.lifecycle().Audit = func(r model.RestartResult) {
		mu.Lock()
		audited = append(audited, r.ID+" "+r.Result)
		mu.Unlock()
	}
	addRestartAgent(t, d, f, "k3f9a2", sessA)
	addRestartAgent(t, d, f, "busy03", sessA)
	d.Store.Update("busy03", func(e *store.Entry) bool { e.SetStatus(model.Running); return true })
	d.Restart("busy03", false, false)
	d.Restart("k3f9a2", false, false)
	waitRestartDone(t, d, "k3f9a2")
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(audited, ", ") != "busy03 skipped, k3f9a2 restarted" {
		t.Errorf("audited %q", audited)
	}
}

// While Claude quits and comes back, the agent shows starting, so the queue
// and the screens wait for it rather than for an idle agent that isn't there.
func TestRestartShowsStartingUntilClaudeIsBack(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "k3f9a2", sessA)
	start := rsNew
	var during model.Status
	rsNew = func(name, dir string, env, argv []string) error {
		e, _ := d.Store.Get("k3f9a2")
		during = e.A.Status
		return start(name, dir, env, argv)
	}
	d.Restart("k3f9a2", false, false)
	if r := waitRestartDone(t, d, "k3f9a2"); r.Result != model.RestartDone {
		t.Fatalf("result %+v", r)
	}
	if during != model.Starting {
		t.Errorf("status while Claude came back: %s", during)
	}
}

// Create starts each tool in a session of its own and refuses what it can't
// start, before anything runs.
func TestCreateStartsTheTool(t *testing.T) {
	l, srv, _ := newLifecycle(t)
	dir := t.TempDir()
	id, err := l.Create(controller.CreateOpts{Dir: dir, Tool: "claude", Title: "made-up title", Account: "work"})
	if err != nil {
		t.Fatal(err)
	}
	e, _ := l.Store.Get(id)
	if e.Account != "work" || e.SessionID == "" || e.A.Status != model.Starting || !srv.Has(e.TmuxName) {
		t.Fatalf("claude: %+v account %q", e.A, e.Account)
	}
	if c := strings.Join(srv.argv[e.TmuxName], " "); !strings.Contains(c, "'--session-id' '"+e.SessionID+"'") {
		t.Errorf("claude started with %q", c)
	}
	if _, err := l.Create(controller.CreateOpts{Dir: dir, Tool: "claude", Account: "nope"}); err == nil {
		t.Error("an unknown account started")
	}
	if _, err := l.Create(controller.CreateOpts{Dir: filepath.Join(dir, "missing"), Tool: "shell"}); err == nil {
		t.Error("a missing folder started")
	}
	if _, err := l.Create(controller.CreateOpts{Dir: dir, Tool: "vim"}); err == nil {
		t.Error("an unknown tool started")
	}
	if n := len(srv.log()); n != 1 {
		t.Errorf("%d sessions started, want 1", n)
	}
	if err := l.Resume(id); err == nil {
		t.Error("resumed a running agent")
	}
}

// Agents lost with the server wait for a restore by hand unless restore is
// "auto"; simulated and watched agents are never lost.
func TestMarkLostFollowsTheRestoreSetting(t *testing.T) {
	for _, auto := range []bool{false, true} {
		l, _, _ := newLifecycle(t)
		l.AutoRestore = func() bool { return auto }
		l.Store.Add(&store.Entry{Session: store.Tmux("a-lost01"), A: model.Agent{ID: "lost01", Tool: "shell", Status: model.Exited}})
		l.Store.Add(&store.Entry{Session: store.Tmux("a-sim003"), Sim: true, A: model.Agent{ID: "sim003", Tool: "claude", Status: model.Exited}})
		l.MarkLost([]string{"lost01", "sim003"}, "made-up: server stopped")
		if due := len(l.restoreSignal()) == 1; due != auto {
			t.Errorf("restore auto %v: a restore due %v", auto, due)
		}
		if e, _ := l.Store.Get("lost01"); !e.A.Lost {
			t.Error("the agent isn't lost")
		}
		if e, _ := l.Store.Get("sim003"); e.A.Lost {
			t.Error("a simulated agent is lost")
		}
	}
}

// A session started again from what was read off disk (history, a
// transcript) shows its last prompt redacted from the first frame.
func TestStartResumedShowsThePromptRedacted(t *testing.T) {
	l, srv, _ := newLifecycle(t)
	secret := "export ANTHROPIC_API_KEY=sk-ant-api03-" + strings.Repeat("y", 40)
	id, err := l.StartResumed(sessA, t.TempDir(), "made-up", "", secret, acctHome, "")
	if err != nil {
		t.Fatal(err)
	}
	e, _ := l.Store.Get(id)
	if strings.Contains(e.A.LastPrompt, "sk-ant-api03") || e.A.LastPrompt == "" || !srv.Has(e.TmuxName) {
		t.Errorf("last prompt %q", e.A.LastPrompt)
	}
}
