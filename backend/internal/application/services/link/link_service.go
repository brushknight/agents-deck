// Package link runs the agent map's lines: the links between agents, each
// agent's rank and project, and the tree of agents below one agent. Who may
// change what is the edit rule in domain/link.
package link

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	linkrule "github.com/brushknight/agents-deck/backend/internal/domain/link"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Done is a command's result when it has nothing to say.
type Done = struct{}

// Parts is what the service works on.
type Parts struct {
	Store *store.Store // this machine's agents: their ranks and projects are set here
	// Deck is the deck's state (readmodel/deck): every agent and its rank,
	// other machines' too, as the edit rule reads them.
	Deck  interface{ Snapshot() model.State }
	Links *links.Book // nil: this deck keeps no links
	// FindProject is the id of the project with this id or name (nil: there
	// are no projects).
	FindProject func(ref string) (id string, ok bool)
	// Agents is the deck as by sees it (the magic trick hides some agents
	// from some screens).
	Agents func(by access.Caller) []model.Agent
	Now    func() time.Time // the clock
}

// Service runs the links, ranks and projects commands and the link queries.
type Service struct{ parts func() Parts }

// NewService is the service over the parts parts gives. It asks for them
// on every command, so a part wired later counts.
func NewService(parts func() Parts) *Service { return &Service{parts: parts} }

// Register puts the link commands and queries on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Link)
	bus.Register(b, s.Unlink)
	bus.Register(b, s.Rank)
	bus.Register(b, s.Project)
	bus.Register(b, s.List)
	bus.Register(b, s.Hierarchy)
}

// ErrUnknownCaller: an MCP call from an agent the deck can't tell.
var ErrUnknownCaller = errors.New("the deck can't tell which agent is calling, so it can't check what it may change; call from an agent the deck knows")

// editor is who is changing links, ranks or projects: an agent's id, or ""
// with all true for the page, agentctl and devices. It is read from the
// caller's name, as the audit log writes it: an MCP call names its agent.
// The name is a label; the caller's scope was checked already.
func editor(by access.Caller) (agent string, all bool, err error) {
	who := access.ParseCaller(by.String())
	switch {
	case who.Kind != access.KindToken:
		return "", true, nil
	case who.Agent != "":
		return who.Agent, false, nil
	}
	return "", false, ErrUnknownCaller
}

// EditsAll: by changes any link, rank or project (the page, agentctl, a
// device), without the edit rule.
func EditsAll(by access.Caller) bool {
	_, all, err := editor(by)
	return all && err == nil
}

// ranks is every agent on the deck (other machines' too) and its rank.
func ranks(deck interface{ Snapshot() model.State }) map[string]int {
	out := map[string]int{}
	for _, a := range deck.Snapshot().Agents {
		out[a.ID] = a.Rank
	}
	return out
}

func refused(err error) error { return apperrors.With(apperrors.ErrForbidden, err.Error()) }

func noAgent(id string) error { return apperrors.With(apperrors.ErrAgentNotFound, "no agent "+id) }

// Link links agents a and b. Linking two agents already linked is fine.
func (s *Service) Link(_ context.Context, c linkset.LinkSetCommand) (Done, error) {
	return Done{}, s.change(c.Caller, c.A, c.B, true)
}

// Unlink removes the link between two agents.
func (s *Service) Unlink(_ context.Context, c linkremove.LinkRemoveCommand) (Done, error) {
	return Done{}, s.change(c.Caller, c.A, c.B, false)
}

func (s *Service) change(by access.Caller, a, b string, link bool) error {
	p := s.parts()
	if p.Links == nil {
		return apperrors.With(apperrors.ErrMissing, "this deck keeps no links")
	}
	if _, err := links.NewPair(a, b); err != nil {
		return apperrors.With(apperrors.ErrInvalid, err.Error())
	}
	agent, all, err := editor(by)
	if err != nil {
		return refused(err)
	}
	rs := ranks(p.Deck)
	if link { // a link is made between agents on the deck; any link can go
		for _, id := range []string{a, b} {
			if _, ok := rs[id]; !ok {
				return noAgent(id)
			}
		}
	}
	if !all {
		if _, ok := rs[agent]; !ok {
			return refused(ErrUnknownCaller)
		}
		if err := linkrule.MayLink(agent, rs, a, b); err != nil {
			return refused(err)
		}
	}
	var changed bool
	if link {
		changed, err = p.Links.Link(a, b)
	} else {
		changed, err = p.Links.Unlink(a, b)
	}
	switch {
	case errors.Is(err, links.ErrFull):
		return apperrors.With(apperrors.ErrConflict, err.Error())
	case err != nil:
		return err
	case !link && !changed:
		return apperrors.With(apperrors.ErrMissing, a+" and "+b+" aren't linked")
	}
	if changed {
		p.Store.Touch() // every screen gets the state again
	}
	return nil
}

// Rank gives an agent its rank.
func (s *Service) Rank(_ context.Context, c agentrank.AgentRankCommand) (Done, error) {
	p := s.parts()
	if c.Rank < sessions.MinRank || c.Rank > sessions.MaxRank {
		return Done{}, apperrors.With(apperrors.ErrInvalid, fmt.Sprintf("a rank is %d to %d", sessions.MinRank, sessions.MaxRank))
	}
	if err := mayEdit(p, c.Caller, c.AgentID, &c.Rank); err != nil {
		return Done{}, err
	}
	return Done{}, storeErr(c.AgentID, p.Store.SetRank(c.AgentID, c.Rank))
}

// Project puts an agent in a project, in none, or back in the project of
// its folder.
func (s *Service) Project(_ context.Context, c agentproject.AgentProjectCommand) (Done, error) {
	p := s.parts()
	var set *string
	if c.Project != nil {
		pid := ""
		if *c.Project != "" {
			id, ok := "", false
			if p.FindProject != nil {
				id, ok = p.FindProject(*c.Project)
			}
			if !ok {
				return Done{}, apperrors.With(apperrors.ErrInvalid, "no project "+*c.Project)
			}
			pid = id
		}
		set = &pid
	}
	if err := mayEdit(p, c.Caller, c.AgentID, nil); err != nil {
		return Done{}, err
	}
	return Done{}, storeErr(c.AgentID, p.Store.SetProject(c.AgentID, set))
}

// MayEdit runs the edit rule for by changing agent id's rank (rank: the new
// rank) or its project (rank nil). A change to another machine's agent
// passes it here before it goes there, since that machine sees the call as
// this machine's.
func (s *Service) MayEdit(by access.Caller, id string, rank *int) error {
	return mayEdit(s.parts(), by, id, rank)
}

func mayEdit(p Parts, by access.Caller, id string, rank *int) error {
	agent, all, err := editor(by)
	if err != nil {
		return refused(err)
	}
	if all {
		return nil
	}
	rs := ranks(p.Deck)
	if _, ok := rs[agent]; !ok {
		return refused(ErrUnknownCaller)
	}
	if _, ok := rs[id]; !ok {
		return noAgent(id)
	}
	if rank != nil {
		err = linkrule.MayRank(agent, rs, id, *rank)
	} else {
		err = linkrule.MayProject(agent, rs, id)
	}
	if err != nil {
		return refused(err)
	}
	return nil
}

func storeErr(id string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNoAgent):
		return noAgent(id)
	}
	return apperrors.With(apperrors.ErrInvalid, err.Error())
}

// List is every link between agents.
func (s *Service) List(_ context.Context, _ linklist.LinkListQuery) ([]links.Pair, error) {
	p := s.parts()
	if p.Links == nil {
		return []links.Pair{}, nil
	}
	return p.Links.All(), nil
}

// Hierarchy is the tree below the agent the query names; with none, below
// the calling agent; when the deck can't tell who calls, every tree from
// its top.
func (s *Service) Hierarchy(_ context.Context, q hierarchyget.HierarchyGetQuery) (string, error) {
	p := s.parts()
	root := q.AgentID
	if root == "" {
		root = callingAgent(q.Caller)
	}
	var list []model.Agent
	if p.Agents != nil {
		list = p.Agents(q.Caller)
	}
	on := make(map[string]model.Agent, len(list))
	for _, a := range list {
		on[a.ID] = a
	}
	if _, ok := on[root]; root != "" && !ok {
		return "", apperrors.With(apperrors.ErrAgentNotFound, fmt.Sprintf("no agent %s on the deck: list_agents shows the ids", root))
	}
	var all []links.Pair
	if p.Links != nil {
		all = p.Links.All()
	}
	g := Graph(all, on)
	if root == "" {
		// Nobody to start from (claude.ai, the desktop app, a token used
		// outside the deck): start from the top of every tree.
		return Tree(Tops(g, on), g, on, p.Now()), nil
	}
	return Tree([]string{root}, g, on, p.Now()), nil
}

// callingAgent is the agent an MCP call comes from ("" when the deck can't
// tell), from the caller's name: mcp:<token>/<agent id>.
func callingAgent(by access.Caller) string {
	if c := access.ParseCaller(by.String()); c.Kind == access.KindToken {
		return c.Agent
	}
	return ""
}
