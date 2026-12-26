package deck

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/agentget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// fakeAgents is the store as the read model sees it.
type fakeAgents struct {
	mu      sync.Mutex
	entries []sessions.Entry
	touched int
}

func (f *fakeAgents) Entries() []sessions.Entry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sessions.Entry(nil), f.entries...)
}

func (f *fakeAgents) Names() (string, string) { return "made-up-mac", "0.0.1-test" }

func (f *fakeAgents) Touch() {
	f.mu.Lock()
	f.touched++
	f.mu.Unlock()
}

func (f *fakeAgents) touches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.touched
}

type notices []model.Notice

func (n notices) Notices() []model.Notice { return n }

type trick TrickState

func (t *trick) Trick() TrickState { return TrickState(*t) }

var t0 = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

func rank(n int) *int { return &n }

// three agents, given out of slot order: a Claude agent in a project
// folder, a Codex agent, and a Claude agent whose project was set by hand.
func threeAgents() *fakeAgents {
	return &fakeAgents{entries: []sessions.Entry{
		{A: model.Agent{ID: "c2", Slot: 2, Tool: "claude", Cwd: "/work/notes", Status: model.Idle}, ProjectSet: true, ProjectID: "p2", Account: "work"},
		{A: model.Agent{ID: "a0", Slot: 0, Tool: "claude", Cwd: "/work/shop", Status: model.Running, StatusSince: t0.Add(-time.Hour)},
			Account: "work", Transcript: "/t/a0.jsonl", Rank: rank(80)},
		{A: model.Agent{ID: "b1", Slot: 1, Tool: "codex", Cwd: "/work/shop/api", Status: model.Idle, Project: &model.Project{ID: "kept"}}},
	}}
}

// every source, each with an answer that names where it came from.
func withSources(m *Model) {
	m.Now = func() time.Time { return t0 }
	m.Hats = HatFunc(func(cwd string) *model.Hat { return &model.Hat{Shape: "cap", Color: "hat:" + cwd} })
	m.Accounts = AccountFunc(func(name, transcript string) *model.Account {
		return &model.Account{Name: name, Color: "from " + transcript}
	})
	m.Projects = ProjectFunc(func(cwd string) (*model.Project, string) {
		return &model.Project{ID: "by-folder", Name: cwd}, "/work"
	})
	m.ProjectByID = ProjectByIDFunc(func(id string) *model.Project { return &model.Project{ID: id, Name: "by id " + id} })
	m.Queued = QueuedFunc(func() map[string]int { return map[string]int{"a0": 2, "b1": 1} })
	m.Pets = PetFunc(func(a model.Agent) *model.Pet { return &model.Pet{Name: "pet of " + a.ID} })
	m.Slow = SlowFunc(func() (map[string]string, map[string]float64) {
		return map[string]string{"a0": "guard", "b1": "you"}, map[string]float64{"a0": 41.5, "c2": 3}
	})
	m.Limits = LimitsFunc(func() []model.Limits {
		return []model.Limits{{Tool: "codex", Level: "out", Windows: []model.LimitWindow{{ID: "seven_day", Level: "out", Hit: true, ResetsAt: t0.Add(48 * time.Hour)}}}}
	})
	m.Notices = notices{{Kind: model.NoticeTelegramApproval, Count: 1, Since: t0}}
	m.Machine = MachineFunc(func() string { return "made-up-mac" })
	m.Remote = RemoteFunc(func() []model.Agent {
		return []model.Agent{{ID: "r1@attic", Slot: 0, AttentionSlot: 4, Machine: "attic"}, {ID: "r2@attic", Slot: 7, Machine: "attic"}}
	})
	m.StuckAfter = StuckAfterFunc(func() time.Duration { return 30 * time.Minute })
}

func byID(st model.State) map[string]model.Agent {
	out := map[string]model.Agent{}
	for _, a := range st.Agents {
		out[a.ID] = a
	}
	return out
}

func ids(st model.State) string {
	var out []string
	for _, a := range st.Agents {
		out = append(out, a.ID)
	}
	return strings.Join(out, ",")
}

// Each field of an agent comes from its own source, keyed the way the
// store's entry says.
func TestSnapshotFromEachSource(t *testing.T) {
	m := New(threeAgents())
	withSources(m)
	st := m.Snapshot()
	if st.Server.Name != "made-up-mac" || st.Server.Version != "0.0.1-test" || st.Server.Time.IsZero() {
		t.Errorf("server %+v", st.Server)
	}
	if len(st.Limits) != 1 || st.Limits[0].Tool != "codex" || len(st.Notices) != 1 || st.Notices[0].Kind != model.NoticeTelegramApproval {
		t.Errorf("limits %+v notices %+v", st.Limits, st.Notices)
	}
	got := byID(st)
	a, b, c := got["a0"], got["b1"], got["c2"]
	if a.Rank != 80 || b.Rank != sessions.DefaultRank {
		t.Errorf("ranks %d %d", a.Rank, b.Rank)
	}
	if !a.Stuck || b.Stuck || c.Stuck {
		t.Errorf("stuck %v %v %v", a.Stuck, b.Stuck, c.Stuck)
	}
	if a.Queued != 2 || b.Queued != 1 || c.Queued != 0 {
		t.Errorf("queued %d %d %d", a.Queued, b.Queued, c.Queued)
	}
	if !a.Slowed || a.SlowedByYou || a.CPU != 41.5 || !b.Slowed || !b.SlowedByYou || b.CPU != 0 || c.Slowed || c.CPU != 3 {
		t.Errorf("slow %+v %+v %+v", a, b, c)
	}
	if a.Hat == nil || a.Hat.Color != "hat:/work/shop" || b.Hat.Color != "hat:/work/shop/api" {
		t.Errorf("hats %+v %+v", a.Hat, b.Hat)
	}
	if a.Account == nil || a.Account.Name != "work" || a.Account.Color != "from /t/a0.jsonl" || b.Account != nil {
		t.Errorf("accounts: claude %+v, codex %+v", a.Account, b.Account) // Codex agents have no account
	}
	if a.Pet == nil || a.Pet.Name != "pet of a0" || c.Pet.Name != "pet of c2" {
		t.Errorf("pets %+v %+v", a.Pet, c.Pet)
	}
	if a.Project == nil || a.Project.ID != "by-folder" || a.ProjectFolder != "/work" {
		t.Errorf("project by folder %+v %q", a.Project, a.ProjectFolder)
	}
	if c.Project == nil || c.Project.Name != "by id p2" || c.ProjectFolder != "" {
		t.Errorf("project set by hand %+v %q", c.Project, c.ProjectFolder)
	}
	if !b.OutUntil.Equal(t0.Add(48*time.Hour)) || !a.OutUntil.IsZero() {
		t.Errorf("out until: codex %v, claude %v", b.OutUntil, a.OutUntil)
	}
	for _, x := range []model.Agent{a, b, c} {
		if !x.Reachable || x.Machine != "made-up-mac" {
			t.Errorf("%s: reachable %v machine %q", x.ID, x.Reachable, x.Machine)
		}
	}
}

// This machine's agents in slot order, then the other machines', after
// the last slot in their own order and out of the "Needs you" grid.
// LocalSnapshot leaves the other machines' out.
func TestSnapshotOrder(t *testing.T) {
	m := New(threeAgents())
	withSources(m)
	st := m.Snapshot()
	if got := ids(st); got != "a0,b1,c2,r1@attic,r2@attic" {
		t.Fatalf("order %s", got)
	}
	r := byID(st)
	if r["r1@attic"].Slot != 3 || r["r2@attic"].Slot != 4 || r["r1@attic"].AttentionSlot != 0 {
		t.Errorf("remote slots %+v %+v", r["r1@attic"], r["r2@attic"])
	}
	if r["r1@attic"].Machine != "attic" || r["r1@attic"].Reachable {
		t.Errorf("a remote agent keeps what its machine said: %+v", r["r1@attic"])
	}
	if got := ids(m.LocalSnapshot()); got != "a0,b1,c2" {
		t.Errorf("local %s", got)
	}
}

// With no sources, the agents are as the store keeps them: a project
// that came with the agent stays, one set by hand to nothing is none.
func TestSnapshotWithoutSources(t *testing.T) {
	st := New(threeAgents()).Snapshot()
	got := byID(st)
	b, c := got["b1"], got["c2"]
	if b.Project == nil || b.Project.ID != "kept" || c.Project != nil {
		t.Errorf("projects %+v %+v", b.Project, c.Project)
	}
	for _, a := range st.Agents {
		if a.Hat != nil || a.Account != nil || a.Pet != nil || a.Queued != 0 || a.Slowed || a.Stuck || a.Machine != "" || !a.Reachable {
			t.Errorf("%s: %+v", a.ID, a)
		}
	}
	if st.Limits != nil || st.Notices != nil || len(st.Agents) != 3 {
		t.Errorf("limits %v notices %v agents %d", st.Limits, st.Notices, len(st.Agents))
	}
}

// Every snapshot asks again: nothing is kept from the last one.
func TestSnapshotReadsAgain(t *testing.T) {
	f := threeAgents()
	m := New(f)
	queued := 1
	m.Queued = QueuedFunc(func() map[string]int { return map[string]int{"a0": queued} })
	if a := byID(m.Snapshot())["a0"]; a.Queued != 1 {
		t.Fatalf("queued %d", a.Queued)
	}
	queued = 3
	f.entries[1].A.Title = "renamed"
	f.entries = f.entries[:2]
	st := m.Snapshot()
	if a := byID(st)["a0"]; a.Queued != 3 || a.Title != "renamed" || len(st.Agents) != 2 {
		t.Errorf("second snapshot: %+v (%d agents)", a, len(st.Agents))
	}
}

// Background mode and CPU come from the CPU guard's slower, each time, and
// aren't written to the agent the store keeps.
func TestSnapshotSlow(t *testing.T) {
	f := threeAgents()
	m := New(f)
	m.Slow = SlowFunc(func() (map[string]string, map[string]float64) {
		return map[string]string{"a0": "guard"}, map[string]float64{"a0": 41.5}
	})
	if a := byID(m.Snapshot())["a0"]; !a.Slowed || a.CPU != 41.5 {
		t.Errorf("snapshot %+v", a)
	}
	if a := f.entries[1].A; a.Slowed || a.CPU != 0 {
		t.Errorf("written to the store's agent: %+v", a)
	}
}

// The magic trick: the giver doesn't see what the receiver took, and both
// learn their part; everyone else sees the deck as it is.
func TestView(t *testing.T) {
	m := New(threeAgents())
	st := m.Snapshot()
	if v := m.View(st, "giver"); v.Magic != nil || ids(v) != "a0,b1,c2" {
		t.Errorf("no trick: %+v %s", v.Magic, ids(v))
	}
	tr := &trick{On: true, Giver: "giver", Receiver: "receiver", GiverArrive: "top-left", GiverLeave: "bottom-left",
		ReceiverArrive: "top-right", ReceiverLeave: "bottom-right"}
	m.Magic = tr
	if v := m.View(st, "giver"); v.Magic == nil || v.Magic.Role != "giver" || v.Magic.Taken || v.Magic.Arrive != "top-left" || v.Magic.Leave != "bottom-left" || ids(v) != "a0,b1,c2" {
		t.Errorf("giver, nothing taken: %+v %s", v.Magic, ids(v))
	}
	tr.Taken = map[string]bool{"b1": true}
	if v := m.View(st, "giver"); !v.Magic.Taken || ids(v) != "a0,c2" {
		t.Errorf("giver, b1 taken: %+v %s", v.Magic, ids(v))
	}
	if v := m.View(st, "receiver"); v.Magic == nil || v.Magic.Role != "receiver" || !v.Magic.Taken || v.Magic.Arrive != "top-right" || v.Magic.Leave != "bottom-right" || ids(v) != "a0,b1,c2" {
		t.Errorf("receiver: %+v %s", v.Magic, ids(v))
	}
	for _, other := range []string{"local", "web", "mcp:giver", "giver@attic"} {
		if v := m.View(st, other); v.Magic != nil || ids(v) != "a0,b1,c2" {
			t.Errorf("%s: %+v %s", other, v.Magic, ids(v))
		}
	}
	if ids(st) != "a0,b1,c2" {
		t.Errorf("the view changed the state it was given: %s", ids(st))
	}
	tr.On = false
	if v := m.View(st, "giver"); v.Magic != nil || ids(v) != "a0,b1,c2" {
		t.Errorf("trick off: %+v %s", v.Magic, ids(v))
	}
}

func device(name string, scope access.Scope) access.Caller {
	return access.Caller{Kind: access.KindDevice, Name: name}.Holding(scope, access.Network)
}

// The deckstate query on the bus: the caller's view, and nothing for a
// caller with no scope.
func TestStateQuery(t *testing.T) {
	m := New(threeAgents())
	m.Magic = &trick{On: true, Giver: "giver", Receiver: "receiver", Taken: map[string]bool{"a0": true}}
	b := bus.New(nil, nil, nil)
	Register(b, m)
	ask := func(by access.Caller) (model.State, error) {
		return bus.Ask[deckstate.DeckStateQuery, model.State](context.Background(), b, deckstate.DeckStateQuery{Caller: by})
	}
	if st, err := ask(device("giver", access.View)); err != nil || ids(st) != "b1,c2" || st.Magic == nil {
		t.Errorf("giver: %v %s", err, ids(st))
	}
	if st, err := ask(device("panel", access.Admin)); err != nil || ids(st) != "a0,b1,c2" || st.Magic != nil {
		t.Errorf("another device: %v %s", err, ids(st))
	}
	if st, err := ask(device("giver", access.View).At("attic")); err != nil || ids(st) != "a0,b1,c2" {
		t.Errorf("the giver's name from another machine: %v %s", err, ids(st))
	}
	if _, err := ask(access.Caller{Kind: access.KindDevice, Name: "giver"}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("no scope: %v", err)
	}
}

// The agentget query: one agent as its caller sees the deck.
func TestAgentQuery(t *testing.T) {
	m := New(threeAgents())
	m.Queued = QueuedFunc(func() map[string]int { return map[string]int{"b1": 4} })
	m.Magic = &trick{On: true, Giver: "giver", Receiver: "receiver", Taken: map[string]bool{"b1": true}}
	get := func(id string, by access.Caller) (model.Agent, error) {
		return m.Agent(context.Background(), agentget.AgentGetQuery{AgentID: id, Caller: by})
	}
	if a, err := get("b1", device("panel", access.View)); err != nil || a.ID != "b1" || a.Queued != 4 {
		t.Errorf("b1: %+v %v", a, err)
	}
	if _, err := get("b1", device("giver", access.View)); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("b1, taken from the giver: %v", err)
	}
	if _, err := get("zz9", device("panel", access.View)); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("no such agent: %v", err)
	}
}
