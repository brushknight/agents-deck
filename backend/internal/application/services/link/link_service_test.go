package link

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentproject"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrank"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hierarchyget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/linklist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

var (
	socket = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	now    = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
)

// mcp is an MCP token's caller, from agent (none: the deck can't tell).
func mcp(agent string) access.Caller {
	return access.Token("main", agent).Holding(access.Admin, access.Network)
}

// newBus is the service on a bus, over a deck of lead (80), mid (60), low1
// and low2 (50) and peer (60), links kept in memory, and two projects.
func newBus(t *testing.T, p Parts) (*bus.Bus, Parts) {
	t.Helper()
	if p.Store == nil {
		p.Store = store.New(nil, "test", "0")
		for id, rank := range map[string]int{"lead": 80, "mid": 60, "low1": 50, "low2": 50, "peer": 60} {
			p.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Title: id + " title", Status: model.Idle}})
			if err := p.Store.SetRank(id, rank); err != nil {
				t.Fatal(err)
			}
		}
	}
	if p.FindProject == nil {
		p.FindProject = func(ref string) (string, bool) {
			for id, name := range map[string]string{"p01": "Garden app", "p02": "Pond"} {
				if ref == id || strings.EqualFold(ref, name) {
					return id, true
				}
			}
			return "", false
		}
	}
	if p.Deck == nil {
		p.Deck = deck.New(p.Store)
	}
	if p.Agents == nil {
		p.Agents = func(access.Caller) []model.Agent { return p.Deck.Snapshot().Agents }
	}
	p.Now = func() time.Time { return now }
	b := bus.New(nil, nil, nil)
	Register(b, NewService(func() Parts { return p }))
	return b, p
}

func withLinks(t *testing.T) Parts {
	t.Helper()
	l, err := links.Open("")
	if err != nil {
		t.Fatal(err)
	}
	return Parts{Links: l}
}

func send[M bus.Message](b *bus.Bus, m M) error {
	_, err := bus.Send[M, Done](context.Background(), b, m)
	return err
}

// Every command and query needs what its route needs, on the network
// surface; links take no agent's lock, and ranks and projects don't wait
// for one either.
func TestService_Messages(t *testing.T) {
	b, _ := newBus(t, withLinks(t))
	got := map[string]string{}
	for _, m := range b.Messages() {
		lock := "none"
		if _, aimed := m.(bus.Aimed); aimed {
			lock = "locked"
			if _, free := m.(bus.Unlocked); free {
				lock = "unlocked"
			}
		}
		got[m.Name()] = fmt.Sprintf("%s %v %s", m.Need(), m.Surface() == access.Network, lock)
	}
	want := map[string]string{
		"PUT /v1/links/{a}/{b}":       "admin true none",
		"DELETE /v1/links/{a}/{b}":    "admin true none",
		"PUT /v1/agents/{id}/rank":    "admin true unlocked",
		"PUT /v1/agents/{id}/project": "admin true unlocked",
		"GET /v1/links":               "view true none",
		"MCP get_hierarchy":           "view true none",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if a := bus.Action(linkset.LinkSetCommand{A: "a1", B: "b2"}); a != "PUT /v1/links/a1/b2" {
		t.Errorf("link action %q", a)
	}
	if a := bus.Action(linkremove.LinkRemoveCommand{A: "a1", B: "b2"}); a != "DELETE /v1/links/a1/b2" {
		t.Errorf("unlink action %q", a)
	}
}

// The edit rule: an agent over MCP changes what ranks below it, and itself;
// the page, agentctl and devices change anything; an MCP call from no
// known agent changes nothing.
func TestService_EditRule(t *testing.T) {
	b, p := newBus(t, withLinks(t))
	for _, c := range []struct {
		name string
		err  error
		kind error
	}{
		{"mid links two below it", send(b, linkset.LinkSetCommand{A: "low1", B: "low2", Caller: mcp("mid")}), nil},
		{"mid links peer", send(b, linkset.LinkSetCommand{A: "low1", B: "peer", Caller: mcp("mid")}), apperrors.ErrForbidden},
		{"mid links itself", send(b, linkset.LinkSetCommand{A: "mid", B: "lead", Caller: mcp("mid")}), nil},
		{"no agent", send(b, linkset.LinkSetCommand{A: "low1", B: "low2", Caller: mcp("")}), apperrors.ErrForbidden},
		{"an agent not on the deck", send(b, linkset.LinkSetCommand{A: "low1", B: "low2", Caller: mcp("ghost")}), apperrors.ErrForbidden},
		{"peer unlinks mid's", send(b, linkremove.LinkRemoveCommand{A: "mid", B: "lead", Caller: mcp("peer")}), apperrors.ErrForbidden},
		{"mid lowers itself", send(b, agentrank.AgentRankCommand{AgentID: "mid", Rank: 55, Caller: mcp("mid")}), nil},
		{"mid raises itself", send(b, agentrank.AgentRankCommand{AgentID: "mid", Rank: 70, Caller: mcp("mid")}), apperrors.ErrForbidden},
		{"lead ranks one to its own", send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: 80, Caller: mcp("lead")}), apperrors.ErrForbidden},
		{"lead ranks low1", send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: 40, Caller: mcp("lead")}), nil},
		{"low2 sets peer's project", send(b, agentproject.AgentProjectCommand{AgentID: "peer", Project: ptr(""), Caller: mcp("low2")}), apperrors.ErrForbidden},
		{"low2 sets its own", send(b, agentproject.AgentProjectCommand{AgentID: "low2", Project: ptr("pond"), Caller: mcp("low2")}), nil},
		{"the socket ranks anyone", send(b, agentrank.AgentRankCommand{AgentID: "lead", Rank: 100, Caller: socket}), nil},
	} {
		if c.kind == nil && c.err != nil || c.kind != nil && !errors.Is(c.err, c.kind) {
			t.Errorf("%s: %v", c.name, c.err)
		}
	}
	if fmt.Sprint(p.Links.All()) != "[[lead mid] [low1 low2]]" {
		t.Errorf("links %v", p.Links.All())
	}
	for id, want := range map[string]int{"mid": 55, "low1": 40, "lead": 100} {
		if r, _ := p.Store.Rank(id); r != want {
			t.Errorf("%s ranks %d", id, r)
		}
	}
	if e, _ := p.Store.Get("low2"); !e.ProjectSet || e.ProjectID != "p02" {
		t.Errorf("low2's project %v %q", e.ProjectSet, e.ProjectID)
	}
	if e, _ := p.Store.Get("peer"); e.ProjectSet {
		t.Errorf("peer's project was set")
	}
	// The sentences stay: who ranks what.
	err := send(b, agentrank.AgentRankCommand{AgentID: "mid", Rank: 70, Caller: mcp("mid")})
	if err == nil || err.Error() != "an agent may lower its own rank (55), not raise it" {
		t.Errorf("%v", err)
	}
	if err := send(b, linkset.LinkSetCommand{A: "low1", B: "low2", Caller: mcp("")}); err == nil || err.Error() != ErrUnknownCaller.Error() {
		t.Errorf("%v", err)
	}
}

func ptr(s string) *string { return &s }

// What is wrong, missing or full, with the words each says.
func TestService_Refusals(t *testing.T) {
	b, _ := newBus(t, withLinks(t))
	none, _ := newBus(t, Parts{})
	for _, c := range []struct {
		err  error
		kind error
		text string
	}{
		{send(none, linkset.LinkSetCommand{A: "low1", B: "low2", Caller: socket}), apperrors.ErrMissing, "this deck keeps no links"},
		{send(none, linkremove.LinkRemoveCommand{A: "low1", B: "low2", Caller: socket}), apperrors.ErrMissing, "this deck keeps no links"},
		{send(b, linkset.LinkSetCommand{A: "low1", B: "low1", Caller: socket}), apperrors.ErrInvalid, ""},
		{send(b, linkset.LinkSetCommand{A: "low1", B: "ghost", Caller: socket}), apperrors.ErrAgentNotFound, "no agent ghost"},
		{send(b, linkremove.LinkRemoveCommand{A: "low1", B: "low2", Caller: socket}), apperrors.ErrMissing, "low1 and low2 aren't linked"},
		{send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: 101, Caller: socket}), apperrors.ErrInvalid, "a rank is 0 to 100"},
		{send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: -1, Caller: socket}), apperrors.ErrInvalid, "a rank is 0 to 100"},
		// The range is checked before the edit rule, as the route does.
		{send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: 101, Caller: mcp("mid")}), apperrors.ErrInvalid, "a rank is 0 to 100"},
		{send(b, agentrank.AgentRankCommand{AgentID: "ghost", Rank: 1, Caller: socket}), apperrors.ErrAgentNotFound, "no agent ghost"},
		{send(b, agentrank.AgentRankCommand{AgentID: "ghost", Rank: 1, Caller: mcp("lead")}), apperrors.ErrAgentNotFound, "no agent ghost"},
		{send(b, agentproject.AgentProjectCommand{AgentID: "low1", Project: ptr("Lake"), Caller: socket}), apperrors.ErrInvalid, "no project Lake"},
		// The project is looked up before the edit rule runs.
		{send(b, agentproject.AgentProjectCommand{AgentID: "top", Project: ptr("Lake"), Caller: mcp("")}), apperrors.ErrInvalid, "no project Lake"},
		{send(b, agentproject.AgentProjectCommand{AgentID: "ghost", Caller: socket}), apperrors.ErrAgentNotFound, "no agent ghost"},
		{send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: 1, Caller: access.Caller{}}), apperrors.ErrForbidden, ""},
	} {
		if !errors.Is(c.err, c.kind) || c.text != "" && c.err.Error() != c.text {
			t.Errorf("%v, want %v %q", c.err, c.kind, c.text)
		}
	}
}

// A link at the limit is refused as not now.
func TestService_LinksFull(t *testing.T) {
	b, p := newBus(t, withLinks(t))
	for i := 0; i < links.Max; i++ {
		id := fmt.Sprintf("x%d", i)
		if _, err := p.Links.Link("low1", id); err != nil {
			t.Fatal(err)
		}
	}
	if err := send(b, linkset.LinkSetCommand{A: "low2", B: "mid", Caller: socket}); !errors.Is(err, apperrors.ErrConflict) || err.Error() != links.ErrFull.Error() {
		t.Errorf("%v", err)
	}
}

// touches says whether f tells every screen the state changed.
func touches(st *store.Store, f func() error) (bool, error) {
	c, stop := st.Subscribe()
	defer stop()
	err := f()
	select {
	case <-c:
		return true, err
	default:
		return false, err
	}
}

// A change tells the screens; a link that was there already, a refusal and
// a rank that stays the same don't.
func TestService_TellsTheScreens(t *testing.T) {
	b, p := newBus(t, withLinks(t))
	for _, c := range []struct {
		name string
		f    func() error
		want bool
	}{
		{"link", func() error { return send(b, linkset.LinkSetCommand{A: "low1", B: "low2", Caller: socket}) }, true},
		{"the same link", func() error { return send(b, linkset.LinkSetCommand{A: "low2", B: "low1", Caller: socket}) }, false},
		{"a refused link", func() error { return send(b, linkset.LinkSetCommand{A: "lead", B: "peer", Caller: mcp("low1")}) }, false},
		{"unlink", func() error { return send(b, linkremove.LinkRemoveCommand{A: "low1", B: "low2", Caller: socket}) }, true},
		{"rank", func() error { return send(b, agentrank.AgentRankCommand{AgentID: "low1", Rank: 10, Caller: socket}) }, true},
		{"project", func() error {
			return send(b, agentproject.AgentProjectCommand{AgentID: "low1", Project: ptr("p01"), Caller: socket})
		}, true},
	} {
		told, err := touches(p.Store, c.f)
		if told != c.want {
			t.Errorf("%s: told %v (%v)", c.name, told, err)
		}
	}
}

// The list: none without a links book, every link with one.
func TestService_List(t *testing.T) {
	none, _ := newBus(t, Parts{})
	if l, err := bus.Ask[linklist.LinkListQuery, []links.Pair](context.Background(), none, linklist.LinkListQuery{Caller: socket}); err != nil || l == nil || len(l) != 0 {
		t.Errorf("none: %v %v", l, err)
	}
	b, p := newBus(t, withLinks(t))
	p.Links.Link("mid", "low1")
	if l, _ := bus.Ask[linklist.LinkListQuery, []links.Pair](context.Background(), b, linklist.LinkListQuery{Caller: socket}); fmt.Sprint(l) != "[[low1 mid]]" {
		t.Errorf("%v", l)
	}
	if _, err := bus.Ask[linklist.LinkListQuery, []links.Pair](context.Background(), b, linklist.LinkListQuery{}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("no caller: %v", err)
	}
}

// The tree starts at the agent named, else the caller, else every top; it
// sees the agents the caller sees.
func TestService_Hierarchy(t *testing.T) {
	var asked access.Caller
	p := withLinks(t)
	b, p := newBus(t, p)
	p.Links.Link("mid", "low1")
	p.Links.Link("mid", "lead")
	hidden := Parts{Store: p.Store, Links: p.Links, Agents: func(by access.Caller) []model.Agent {
		asked = by
		var out []model.Agent
		for _, a := range p.Deck.Snapshot().Agents {
			if a.ID != "low1" {
				out = append(out, a)
			}
		}
		return out
	}}
	hb, _ := newBus(t, hidden)
	ask := func(b *bus.Bus, q hierarchyget.HierarchyGetQuery) (string, error) {
		return bus.Ask[hierarchyget.HierarchyGetQuery, string](context.Background(), b, q)
	}
	if out, err := ask(b, hierarchyget.HierarchyGetQuery{Caller: mcp("mid")}); err != nil || out != `mid "mid title" idle rank 60
  low1 "low1 title" idle rank 50
connected, same or higher rank:
  lead "lead title" idle rank 80
` {
		t.Errorf("the caller's:\n%s %v", out, err)
	}
	if out, _ := ask(b, hierarchyget.HierarchyGetQuery{AgentID: "low1", Caller: mcp("mid")}); !strings.HasPrefix(out, "low1 ") {
		t.Errorf("named:\n%s", out)
	}
	if out, _ := ask(b, hierarchyget.HierarchyGetQuery{Caller: mcp("")}); !strings.HasPrefix(out, "lead ") || strings.Contains(out, "connected") {
		t.Errorf("every top:\n%s", out)
	}
	if _, err := ask(b, hierarchyget.HierarchyGetQuery{AgentID: "ghost", Caller: socket}); !errors.Is(err, apperrors.ErrAgentNotFound) ||
		err.Error() != "no agent ghost on the deck: list_agents shows the ids" {
		t.Errorf("ghost: %v", err)
	}
	if out, _ := ask(hb, hierarchyget.HierarchyGetQuery{Caller: mcp("mid")}); strings.Contains(out, "low1") || asked.String() != "mcp:main/mid" {
		t.Errorf("as the caller sees it (%s):\n%s", asked, out)
	}
	if _, err := ask(b, hierarchyget.HierarchyGetQuery{}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("no caller: %v", err)
	}
}

// A change to another machine's agent runs the rule here first.
func TestService_MayEdit(t *testing.T) {
	_, p := newBus(t, withLinks(t))
	s := NewService(func() Parts { return p })
	if err := s.MayEdit(mcp("mid"), "lead", nil); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("above it: %v", err)
	}
	if err := s.MayEdit(mcp("lead"), "mid", ptrInt(70)); err != nil {
		t.Errorf("below it: %v", err)
	}
	if err := s.MayEdit(mcp("lead"), "ghost@far", nil); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("not on the deck: %v", err)
	}
	if err := s.MayEdit(socket, "ghost@far", nil); err != nil || !EditsAll(socket) || EditsAll(mcp("lead")) || EditsAll(mcp("")) {
		t.Errorf("the socket: %v", err)
	}
}

func ptrInt(n int) *int { return &n }

// The rule checks the caller before the agent it changes: an MCP call from
// an agent the deck doesn't know is refused, even for an agent that isn't
// there.
func TestService_CallerBeforeTarget(t *testing.T) {
	b, _ := newBus(t, withLinks(t))
	for name, err := range map[string]error{
		"rank":    send(b, agentrank.AgentRankCommand{AgentID: "nobody", Rank: 1, Caller: mcp("ghost")}),
		"project": send(b, agentproject.AgentProjectCommand{AgentID: "nobody", Caller: mcp("ghost")}),
		"link":    send(b, linkremove.LinkRemoveCommand{A: "low1", B: "nobody", Caller: mcp("ghost")}),
	} {
		if !errors.Is(err, apperrors.ErrForbidden) || err.Error() != ErrUnknownCaller.Error() {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Any link can go, also one to an agent that has left the deck; only a
// new link needs both agents on it.
func TestService_UnlinkAnAgentThatLeft(t *testing.T) {
	b, p := newBus(t, withLinks(t))
	if _, err := p.Links.Link("low1", "gone"); err != nil {
		t.Fatal(err)
	}
	if err := send(b, linkremove.LinkRemoveCommand{A: "gone", B: "low1", Caller: socket}); err != nil {
		t.Errorf("unlink: %v", err)
	}
	if len(p.Links.All()) != 0 {
		t.Errorf("links %v", p.Links.All())
	}
	if err := send(b, linkremove.LinkRemoveCommand{A: "low1", B: "nobody", Caller: socket}); !errors.Is(err, apperrors.ErrMissing) || err.Error() != "low1 and nobody aren't linked" {
		t.Errorf("not linked: %v", err)
	}
}

// With no projects, a project name or id is no project; none and the
// folder's project still work.
func TestService_NoProjects(t *testing.T) {
	_, p := newBus(t, Parts{})
	p.FindProject = nil
	b := bus.New(nil, nil, nil)
	Register(b, NewService(func() Parts { return p }))
	if err := send(b, agentproject.AgentProjectCommand{AgentID: "low1", Project: ptr("p01"), Caller: socket}); !errors.Is(err, apperrors.ErrInvalid) || err.Error() != "no project p01" {
		t.Errorf("a project: %v", err)
	}
	if err := send(b, agentproject.AgentProjectCommand{AgentID: "low1", Project: ptr(""), Caller: socket}); err != nil {
		t.Errorf("none: %v", err)
	}
	if err := send(b, agentproject.AgentProjectCommand{AgentID: "low1", Caller: socket}); err != nil {
		t.Errorf("from its folder: %v", err)
	}
}
