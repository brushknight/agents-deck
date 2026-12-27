// Package deck is the deck's read model: the state every screen shows
// (model.State), built from the agents the store keeps and the sources that
// say the rest (hats, accounts, projects, queue counts, pets, background
// mode, limits, notices, other machines, the stuck rule), and shown to each
// caller as it may see it (the magic trick). The deckstate query asks it.
package deck

import (
	"context"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/agentget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/domain/limits"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Model builds the deck's state. Set its sources before anything reads it
// (serve does, before any goroutine starts); a nil source gives nothing.
type Model struct {
	agents Agents

	Hats        Hats
	Accounts    Accounts
	Projects    Projects
	ProjectByID ProjectIndex
	Queued      Queued
	Pets        Pets
	Slow        Slow
	Limits      Limits
	Notices     model.NoticeSource // call Touch on the store when its answer changes
	Machine     Machine
	Color       MachineColor // this machine's colour, on its own agents
	Remote      Remote
	StuckAfter  StuckRule
	Magic       Trick // nil: the trick is off for everyone

	// Now is the clock the stuck rule and the limits read (tests set it).
	Now func() time.Time
}

// New is the read model of agents, with no other source yet.
func New(agents Agents) *Model {
	return &Model{agents: agents, Now: time.Now}
}

// Snapshot is the whole deck: this machine's agents in slot order, then
// the other machines' agents.
func (m *Model) Snapshot() model.State { return m.snapshot(true) }

// LocalSnapshot is Snapshot without other machines' agents: what this
// machine owns (and pushes to them).
func (m *Model) LocalSnapshot() model.State { return m.snapshot(false) }

func (m *Model) snapshot(withRemote bool) model.State {
	entries := m.agents.Entries()
	agents := make([]model.Agent, 0, len(entries))
	for i := range entries {
		a := entries[i].A
		a.Rank = entries[i].RankOf()
		agents = append(agents, a)
	}
	var after time.Duration
	if m.StuckAfter != nil {
		after = m.StuckAfter.StuckAfter()
	}
	var counts map[string]int
	if m.Queued != nil {
		counts = m.Queued.QueuedCounts()
	}
	var slowedBy map[string]string
	var cpu map[string]float64
	if m.Slow != nil {
		slowedBy, cpu = m.Slow.Slowed()
	}
	var ls []model.Limits
	if m.Limits != nil {
		ls = m.Limits.Limits()
	}
	now := m.Now()
	for i := range agents {
		e := &entries[i]
		agents[i].Stuck = Stuck(agents[i], now, after)
		agents[i].Queued = counts[agents[i].ID]
		by := slowedBy[agents[i].ID]
		agents[i].Slowed, agents[i].SlowedByYou, agents[i].CPU = by != "", by == "you", cpu[agents[i].ID]
		if m.Hats != nil {
			agents[i].Hat = m.Hats.HatFor(agents[i].Cwd)
		}
		if m.Accounts != nil && agents[i].Tool == "claude" {
			agents[i].Account = m.Accounts.AccountOf(e.Account, e.Transcript)
		}
		if m.Pets != nil {
			agents[i].Pet = m.Pets.PetOf(agents[i])
		}
		switch {
		case e.ProjectSet:
			agents[i].Project, agents[i].ProjectFolder = nil, ""
			if e.ProjectID != "" && m.ProjectByID != nil {
				agents[i].Project = m.ProjectByID.ProjectByID(e.ProjectID)
			}
		case m.Projects != nil:
			agents[i].Project, agents[i].ProjectFolder = m.Projects.ProjectOf(agents[i].Cwd)
		}
		agents[i].OutUntil = limits.OutUntil(ls, agents[i], now)
		agents[i].Reachable = true
		if m.Machine != nil {
			agents[i].Machine = m.Machine.MachineName()
		}
		if m.Color != nil {
			agents[i].MachineColor = m.Color.MachineColor()
		}
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].Slot < agents[j].Slot })
	if withRemote && m.Remote != nil {
		// Other machines' agents after this machine's own, in their order.
		// (Their place on the board comes with the shared layout.)
		next := 0
		for _, a := range agents {
			next = max(next, a.Slot+1)
		}
		for _, a := range m.Remote.RemoteAgents() {
			a.Slot, a.AttentionSlot = next, 0
			next++
			agents = append(agents, a)
		}
	}
	var ns []model.Notice
	if m.Notices != nil {
		ns = m.Notices.Notices()
	}
	name, version := m.agents.Names()
	return model.State{
		Server:  model.Server{Name: name, Version: version, Time: time.Now().UTC()},
		Agents:  agents,
		Limits:  ls,
		Notices: ns,
	}
}

// State answers the deckstate query: the deck as its caller sees it.
func (m *Model) State(_ context.Context, q deckstate.DeckStateQuery) (model.State, error) {
	return m.View(m.Snapshot(), q.Caller.String()), nil
}

// Agent answers the agentget query: one agent as its caller sees the deck,
// or apperrors.ErrAgentNotFound.
func (m *Model) Agent(_ context.Context, q agentget.AgentGetQuery) (model.Agent, error) {
	for _, a := range m.View(m.Snapshot(), q.Caller.String()).Agents {
		if a.ID == q.AgentID {
			return a, nil
		}
	}
	return model.Agent{}, apperrors.ErrAgentNotFound
}

// Register puts the deck's queries on b: its state, and one agent.
func Register(b *bus.Bus, m *Model) {
	bus.Register(b, m.State)
	bus.Register(b, m.Agent)
}
