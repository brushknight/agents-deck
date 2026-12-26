package agentmap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/mapmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// deck is a deck of agents, by id, that a test changes.
type deck struct{ ids []string }

func (d *deck) Snapshot() model.State {
	var st model.State
	for _, id := range d.ids {
		st.Agents = append(st.Agents, model.Agent{ID: id})
	}
	return st
}

func TestMove(t *testing.T) {
	none := NewService(func() Parts { return Parts{} })
	if _, err := none.Move(context.Background(), mapmove.MapMoveCommand{}); !errors.Is(err, apperrors.ErrUnavailable) || err.Error() != "this deck keeps no map positions" {
		t.Errorf("no positions: %v", err)
	}
	p := agentmap.New(nil)
	s := NewService(func() Parts { return Parts{Positions: p, Deck: &deck{ids: []string{"a1"}}} })
	z := 99.0
	if _, err := s.Move(context.Background(), mapmove.MapMoveCommand{Move: agentmap.Move{Zoom: &z}}); !errors.Is(err, apperrors.ErrInvalid) || err.Error() != "zoom is 0.125 to 8" {
		t.Errorf("bad zoom: %v", err)
	}
	failing := agentmap.New(func([]byte) error { return errors.New("disk full") })
	s = NewService(func() Parts { return Parts{Positions: failing} })
	if _, err := s.Move(context.Background(), mapmove.MapMoveCommand{Move: agentmap.Move{Arrange: true}}); err == nil || err.Error() != "the positions weren't saved: disk full" {
		t.Errorf("failed save: %v", err)
	}
}

// Follow places the deck at once and after every change, saving only what
// changed, and ends with its context, leaving nothing subscribed.
func TestFollowPlacesOnJoin(t *testing.T) {
	saves := make(chan string, 16)
	p := agentmap.New(func(b []byte) error { saves <- string(b); return nil })
	d := &deck{ids: []string{"a1"}}
	hub := notifier.New()
	s := NewService(func() Parts { return Parts{Positions: p, Deck: d} })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Follow(ctx, hub) }()
	wait := func(what string) {
		t.Helper()
		select {
		case <-saves:
		case <-time.After(5 * time.Second):
			t.Fatalf("no save for %s", what)
		}
	}
	wait("the deck at the start")
	if _, ok := p.Spots()["a1"]; !ok {
		t.Fatal("a1 not placed at the start")
	}
	d.ids = append([]string(nil), "a1", "b1") // read by Follow only after the tick
	notifier.Publish(hub, notifier.Deck, notifier.Tick{})
	wait("b1 joining")
	if _, ok := p.Spots()["b1"]; !ok {
		t.Fatal("b1 not placed when it joined")
	}
	notifier.Publish(hub, notifier.Deck, notifier.Tick{}) // nothing new: nothing saved
	time.Sleep(50 * time.Millisecond)
	select {
	case b := <-saves:
		t.Errorf("saved with nothing new: %s", b)
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Follow didn't end")
	}
	if n := hub.Listeners(notifier.Deck.Name()); n != 0 {
		t.Errorf("%d left subscribed", n)
	}
}

// gatedDeck's first read waits for its gate, then gives stale; every read
// after it gives fresh.
type gatedDeck struct {
	reading, gate chan struct{}
	stale, fresh  []model.Agent
	reads         int
}

func (d *gatedDeck) Snapshot() model.State {
	d.reads++
	if d.reads == 1 {
		close(d.reading)
		<-d.gate
		return model.State{Agents: d.stale}
	}
	return model.State{Agents: d.fresh}
}

// placeAround runs Place on a deck whose first read is stale: change runs
// while that read is under way.
func placeAround(t *testing.T, p *agentmap.Positions, stale, fresh []model.Agent, change func()) {
	t.Helper()
	d := &gatedDeck{reading: make(chan struct{}), gate: make(chan struct{}), stale: stale, fresh: fresh}
	s := NewService(func() Parts { return Parts{Positions: p, Deck: d} })
	done := make(chan struct{})
	go func() { defer close(done); s.Place() }()
	<-d.reading
	change()
	close(d.gate)
	<-done
	if d.reads != 2 {
		t.Errorf("the deck was read %d times, want 2 (the stale read, then again)", d.reads)
	}
}

// An agent that leaves while Place reads the deck never gets its spot
// back: nothing would ever remove it.
func TestPlaceNeverBringsBackALeftAgent(t *testing.T) {
	p := agentmap.New(nil)
	if err := p.Place([]agentmap.Agent{{ID: "a1"}}); err != nil {
		t.Fatal(err)
	}
	placeAround(t, p, []model.Agent{{ID: "a1"}, {ID: "x1"}}, []model.Agent{{ID: "a1"}}, func() { p.Remove("x1") })
	if _, ok := p.Spots()["x1"]; ok {
		t.Errorf("x1 left and got a spot: %+v", p.Spots())
	}
}

// A Tidy up while Place reads the deck isn't undone by the older read: a
// tile doesn't go back to its agent's old project.
func TestPlaceNeverUndoesATidyUp(t *testing.T) {
	p := agentmap.New(nil)
	garden, weather := &model.Project{Name: "Garden"}, &model.Project{Name: "Weather"}
	if err := p.Place([]agentmap.Agent{{ID: "a1", Project: "Garden"}, {ID: "b1", Project: "Weather"}}); err != nil {
		t.Fatal(err)
	}
	now := []model.Agent{{ID: "a1", Project: weather}, {ID: "b1", Project: weather}}
	var tidied agentmap.Spot
	placeAround(t, p, []model.Agent{{ID: "a1", Project: garden}, {ID: "b1", Project: weather}}, now, func() {
		if err := p.Apply(agentmap.Move{Arrange: true, All: true}, agentmap.FromDeck(now)); err != nil {
			t.Fatal(err)
		}
		tidied = p.Spots()["a1"]
	})
	if got := p.Spots()["a1"]; got != tidied || got.Project != "weather" {
		t.Errorf("a1 after Tidy up %+v, then %+v", tidied, got)
	}
}
