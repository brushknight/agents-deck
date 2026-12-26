package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentattention"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandoff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/deckorder"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/magicview"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/pethatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/stashtake"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hatlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/magic"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
)

// DeckParts is what the deck's own commands work on. A part left nil makes
// its commands say they aren't available here.
type DeckParts struct {
	Store   *store.Store
	Hats    repository.HatRepository // hats set by folder
	Pets    controller.Hatcher       // nil: Agent pets is off
	Live    controller.Watcher       // Claude sessions started by hand
	Restore controller.Restorer      // agents lost with the tmux server
	Handoff controller.Handoffer
	Magic   magic.Stash
	// Machines is the workspace a restore of another machine's agent goes
	// to (multi-node); nil: none.
	Machines Machines
}

// Deck runs the deck's own commands: where agents sit, hats, pets, the
// magic trick, sessions started by hand, restore and hand over.
type Deck struct{ parts func() DeckParts }

// NewDeck is the deck service over the parts parts gives. It asks for them
// on every command, so a part wired (or switched off) later counts.
func NewDeck(parts func() DeckParts) *Deck { return &Deck{parts: parts} }

// RegisterDeck puts the deck's commands and queries on b.
func RegisterDeck(b *bus.Bus, d *Deck) {
	bus.Register(b, d.Move)
	bus.Register(b, d.Attention)
	bus.Register(b, d.Order)
	bus.Register(b, d.SetHat)
	bus.Register(b, d.SetAgentHat)
	bus.Register(b, d.Hatch)
	bus.Register(b, d.Take)
	bus.Register(b, d.View)
	bus.Register(b, d.AddSession)
	bus.Register(b, d.RestoreSessions)
	bus.Register(b, d.Handoff)
	bus.Register(b, d.Hats)
	bus.Register(b, d.Sessions)
}

// Move puts the agent in another slot on the deck.
func (d *Deck) Move(_ context.Context, c agentmove.AgentMoveCommand) (Done, error) {
	p := d.parts()
	if !p.Store.Place(c.AgentID, c.Slot) {
		return Done{}, apperrors.ErrAgentNotFound
	}
	return Done{}, nil
}

// Attention puts an agent that needs you in another spot on the Needs you
// screen.
func (d *Deck) Attention(_ context.Context, c agentattention.AgentAttentionCommand) (Done, error) {
	p := d.parts()
	switch err := p.Store.PlaceAttention(c.AgentID, c.Spot); {
	case errors.Is(err, store.ErrNoAgent):
		return Done{}, apperrors.ErrAgentNotFound
	case errors.Is(err, store.ErrNotNeedsYou):
		return Done{}, apperrors.With(apperrors.ErrConflict, err.Error())
	case err != nil:
		return Done{}, apperrors.With(apperrors.ErrInvalid, err.Error())
	}
	return Done{}, nil
}

// Order puts the deck in a new order.
func (d *Deck) Order(_ context.Context, c deckorder.DeckOrderCommand) (Done, error) {
	p := d.parts()
	p.Store.Reorder(c.IDs)
	return Done{}, nil
}

// SetHat sets the hat the agents in a folder wear.
func (d *Deck) SetHat(_ context.Context, c hatset.HatSetCommand) (Done, error) {
	return Done{}, d.setHat(c.Folder, c.Shape, c.Color, c.Auto)
}

// SetAgentHat sets the hat for the folder the agent works in.
func (d *Deck) SetAgentHat(_ context.Context, c hatset.AgentHatSetCommand) (Done, error) {
	p := d.parts()
	e, ok := p.Store.Get(c.AgentID)
	if !ok {
		return Done{}, apperrors.ErrAgentNotFound
	}
	if e.A.Cwd == "" {
		return Done{}, apperrors.With(apperrors.ErrInvalid, "this agent has no working folder")
	}
	return Done{}, d.setHat(e.A.Cwd, c.Shape, c.Color, c.Auto)
}

func (d *Deck) setHat(folder, shape, color string, auto bool) error {
	p := d.parts()
	if p.Hats == nil {
		return apperrors.With(apperrors.ErrUnavailable, "hats can't be changed here")
	}
	if !auto && shape == "" {
		return apperrors.With(apperrors.ErrInvalid, `give a "shape" (or "auto": true)`)
	}
	if err := p.Hats.Set(folder, shape, color, auto); err != nil {
		return apperrors.With(apperrors.ErrInvalid, err.Error())
	}
	p.Store.Touch()
	return nil
}

// Hatch hatches the agent's pet egg, when it is ready.
func (d *Deck) Hatch(_ context.Context, c pethatch.PetHatchCommand) (Done, error) {
	p := d.parts()
	if _, ok := p.Store.Get(c.AgentID); !ok {
		return Done{}, apperrors.ErrAgentNotFound
	}
	if p.Pets == nil {
		return Done{}, apperrors.With(apperrors.ErrConflict, "Agent pets is off")
	}
	if err := p.Pets.Hatch(c.AgentID); errors.Is(err, pets.ErrNotReady) {
		return Done{}, apperrors.With(apperrors.ErrConflict, err.Error())
	} else if err != nil {
		return Done{}, err
	}
	p.Store.Touch() // every screen sees it hatch
	return Done{}, nil
}

// Take is the magic trick's receiver taking agents from the giver's screen
// (the ones listed, or all it shows), or giving them back (none listed).
// Only the receiver takes. The receiver gives back, and so may this
// computer (the unix socket: agentctl, the menu bar app, not the
// dashboard); anyone else giving back has nothing to give, which is fine.
func (d *Deck) Take(_ context.Context, c stashtake.StashTakeCommand) (Done, error) {
	p := d.parts()
	on, giver, receiver := p.Magic.Settings()
	who := c.Caller.String()
	take := c.All || len(c.IDs) > 0
	switch {
	case !on && take:
		return Done{}, apperrors.With(apperrors.ErrConflict, "the magic trick is off (Settings, Magic trick)")
	case take && who != receiver:
		return Done{}, apperrors.With(apperrors.ErrForbidden, who+" isn't the magic trick's receiver (Settings, Magic trick)")
	case !take && who != receiver && !onThisComputer(c.Caller):
		return Done{}, nil // nothing of theirs to give back
	}
	ids := c.IDs
	if c.All {
		ids = p.Magic.GiverShows()
	}
	if p.Magic.Hold(who, ids) {
		if len(ids) > 0 {
			log.Printf("magic trick: %s took %d agents from %s", who, len(ids), giver)
		} else {
			log.Printf("magic trick: %s gave the agents back to %s", who, giver)
		}
		p.Store.Touch() // the screens get the state again
	}
	p.Magic.Expire()
	return Done{}, nil
}

// View notes the agents the magic trick's giver shows now. From anyone
// else, it is ignored.
func (d *Deck) View(_ context.Context, c magicview.MagicViewCommand) (Done, error) {
	p := d.parts()
	if on, giver, _ := p.Magic.Settings(); on && c.Caller.String() == giver {
		p.Magic.Shows(c.IDs)
	}
	return Done{}, nil
}

// AddSession puts a Claude session started by hand on the deck.
func (d *Deck) AddSession(_ context.Context, c sessionadd.SessionAddCommand) (Done, error) {
	p := d.parts()
	if p.Live == nil {
		return Done{}, apperrors.With(apperrors.ErrUnavailable, "not available")
	}
	return Done{}, p.Live.AddLive(c.SessionID, c.Slot)
}

// RestoreSessions brings back agents lost with the tmux server: the ones
// listed, or every lost one. Its result is each agent's outcome.
//
// An agent of another machine (<id>@<tag>) is brought back there, by that
// machine, with who asked and their scope: the same restore, sent now and
// never into the outbox. One it couldn't reach comes back failed, with why.
// Without ids, only this machine's own lost agents come back.
func (d *Deck) RestoreSessions(ctx context.Context, c sessionsrestore.SessionsRestoreCommand) (any, error) {
	p := d.parts()
	var here []string
	there := map[string][]string{} // machine tag: its ids there
	var tags []string
	for _, id := range c.IDs {
		local, tag, remote := strings.Cut(id, "@")
		if !remote {
			here = append(here, id)
			continue
		}
		if _, ok := there[tag]; !ok {
			tags = append(tags, tag)
		}
		there[tag] = append(there[tag], local)
	}
	if len(tags) > 0 && c.Caller.FromMachine {
		// Sent by another machine: only this machine's own agents.
		return nil, errGoesOn
	}
	if len(tags) == 0 {
		if p.Restore == nil {
			return nil, apperrors.With(apperrors.ErrUnavailable, "restore is not available")
		}
		return p.Restore.RestoreJSON(c.IDs), nil
	}
	var out []RestoreResult
	if len(here) > 0 {
		if p.Restore == nil {
			for _, id := range here {
				out = append(out, RestoreResult{ID: id, Action: "failed", Error: "restore is not available"})
			}
		} else {
			raw, _ := json.Marshal(p.Restore.RestoreJSON(here))
			var mine []RestoreResult
			_ = json.Unmarshal(raw, &mine)
			out = append(out, mine...)
		}
	}
	for _, tag := range tags {
		out = append(out, restoreOn(ctx, p.Machines, c.Caller, tag, there[tag])...)
	}
	return out, nil
}

// restoreOn brings back ids, lost agents of the machine with tag, there.
// Each comes back with its id here (<id>@<tag>); failed, with why, when it
// couldn't go.
func restoreOn(ctx context.Context, ms Machines, by access.Caller, tag string, ids []string) []RestoreResult {
	failed := func(why string) []RestoreResult {
		out := make([]RestoreResult, len(ids))
		for i, id := range ids {
			out[i] = RestoreResult{ID: id + "@" + tag, Action: "failed", Error: why}
		}
		return out
	}
	if ms == nil {
		return failed("no machine of this workspace has the tag " + tag)
	}
	m, ok := ms.Where(tag)
	if ok && m.Name == ms.Self() {
		return failed("that is this machine's own tag: give the id without @" + tag)
	}
	if !ok || m.Tag != tag {
		return failed("no machine of this workspace has the tag " + tag)
	}
	body, _ := json.Marshal(map[string][]string{"ids": ids})
	code, raw, err := ms.Send(ctx, by, m.Name, "POST", "/v1/restore", body)
	if err != nil {
		return failed(err.Error())
	}
	var r struct {
		Results []RestoreResult `json:"results"`
		Error   string          `json:"error"`
	}
	_ = json.Unmarshal(raw, &r)
	if code != 200 {
		if r.Error == "" {
			r.Error = m.Name + " refused it"
		}
		return failed(r.Error)
	}
	for i := range r.Results {
		if !strings.Contains(r.Results[i].ID, "@") {
			r.Results[i].ID += "@" + tag
		}
	}
	return r.Results
}

// Handoff continues the agent's Claude session in another account. It
// returns the agent now running the conversation.
func (d *Deck) Handoff(_ context.Context, c agenthandoff.AgentHandoffCommand) (string, error) {
	p := d.parts()
	if p.Handoff == nil {
		return "", apperrors.With(apperrors.ErrUnavailable, "handing over is not available")
	}
	return p.Handoff.Handoff(c.AgentID, c.Account)
}

// HatList is the hats there are, and the ones set by folder.
type HatList struct {
	Shapes, Colors []string
	Overrides      map[string]hats.Override
}

// Hats lists the hat shapes and colors, and the hats set by folder.
func (d *Deck) Hats(_ context.Context, _ hatlist.HatListQuery) (HatList, error) {
	p := d.parts()
	l := HatList{Shapes: hats.Shapes, Colors: hats.Colors, Overrides: map[string]hats.Override{}}
	if p.Hats != nil {
		l.Overrides = p.Hats.Overrides()
	}
	return l, nil
}

// Sessions lists the Claude sessions started by hand in other terminals.
func (d *Deck) Sessions(_ context.Context, _ sessionlist.SessionListQuery) (any, error) {
	p := d.parts()
	if p.Live == nil {
		return []any{}, nil
	}
	return p.Live.LiveJSON(), nil
}

// onThisComputer: the unix socket's caller, as its listener built it. A
// device named "local" is a device on the network surface.
func onThisComputer(by access.Caller) bool {
	return by.Kind == access.KindLocal && by.Via == access.Local
}
