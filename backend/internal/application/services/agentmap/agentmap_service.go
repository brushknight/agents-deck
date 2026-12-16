// Package agentmap runs the agent map's writes: moving tiles, where the map
// opens, Tidy up (the mapmove command), and placing every agent that joins
// the deck or changes project. Reading the map (readmodel/agentmap) never
// saves.
package agentmap

import (
	"context"
	"log"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/mapmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Done is a command's result when it has nothing to say.
type Done = struct{}

// Parts is what the service works on.
type Parts struct {
	Positions *agentmap.Positions // nil: this deck keeps no map positions
	// Deck is the whole deck (readmodel/deck), every agent, other
	// machines' too: Tidy up lays them all out, and each gets its spot.
	Deck interface{ Snapshot() model.State }
}

// Service runs the map's writes.
type Service struct{ parts func() Parts }

// NewService is the service over the parts parts gives, asked on every
// command, so a part wired later counts.
func NewService(parts func() Parts) *Service { return &Service{parts: parts} }

// Register puts the map's command on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Move)
}

// ErrNoPositions: the deck keeps no map positions.
var ErrNoPositions = apperrors.With(apperrors.ErrUnavailable, "this deck keeps no map positions")

// Move saves a move. Tidy up lays out the whole deck, whoever asks.
func (s *Service) Move(_ context.Context, cmd mapmove.MapMoveCommand) (Done, error) {
	p := s.parts()
	if p.Positions == nil {
		return Done{}, ErrNoPositions
	}
	if err := cmd.Move.Check(); err != nil {
		return Done{}, apperrors.With(apperrors.ErrInvalid, err.Error())
	}
	if err := p.Positions.Apply(cmd.Move, s.deck(p)); err != nil {
		return Done{}, saveError{err}
	}
	return Done{}, nil
}

// saveError is a move that wasn't saved (a 500, in the words of before).
type saveError struct{ err error }

func (e saveError) Error() string { return "the positions weren't saved: " + e.err.Error() }
func (e saveError) Unwrap() error { return e.err }

func (s *Service) deck(p Parts) []agentmap.Agent {
	if p.Deck == nil {
		return nil
	}
	return agentmap.FromDeck(p.Deck.Snapshot().Agents)
}

// Place gives every agent on the deck that has no spot yet its spot, and
// moves one whose project changed (saved, and told on map.spots). It reads
// the deck again when an agent left or the map was moved while it read
// (Positions.PlaceAt), so it never places an agent that is gone; after a
// few tries it leaves it to the next change.
func (s *Service) Place() {
	p := s.parts()
	if p.Positions == nil || p.Deck == nil {
		return
	}
	for range placeTries {
		gen := p.Positions.Gen()
		done, err := p.Positions.PlaceAt(gen, s.deck(p))
		if err != nil {
			log.Printf("map positions: %v", err)
		}
		if done {
			return
		}
	}
}

// placeTries is how often Place reads the deck again before it waits for
// the next change.
const placeTries = 5

// Follow places the deck now and after every change on it (the deck topic
// of events), until ctx ends: a new agent gets its spot when it joins.
func (s *Service) Follow(ctx context.Context, events notifier.Notifier) {
	changes, stop := notifier.Subscribe(events, notifier.Deck)
	defer stop()
	for {
		s.Place()
		select {
		case <-changes:
		case <-ctx.Done():
			return
		}
	}
}
