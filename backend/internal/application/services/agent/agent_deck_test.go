package agent

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentattention"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandoff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/magicview"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/pethatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/stashtake"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hatlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
)

var (
	socket = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	web    = access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)
)

func device(name string, scope access.Scope) access.Caller {
	return access.Caller{Kind: access.KindDevice, Name: name}.Holding(scope, access.Network)
}

func newDeckBus(t *testing.T, p DeckParts) (*bus.Bus, *store.Store) {
	t.Helper()
	if p.Store == nil {
		p.Store = store.New(nil, "test", "0")
		p.Store.Add(&sessions.Entry{A: model.Agent{ID: "a1", Status: model.Idle, Cwd: "/work/docs"}})
		p.Store.Add(&sessions.Entry{A: model.Agent{ID: "b2", Status: model.Idle}})
	}
	b := bus.New(nil, nil, nil)
	RegisterDeck(b, NewDeck(func() DeckParts { return p }))
	return b, p.Store
}

func run[M bus.Message, R any](t *testing.T, b *bus.Bus, m M) (R, error) {
	t.Helper()
	return bus.Send[M, R](context.Background(), b, m)
}

// Where agents sit: a move to a slot, an agent that isn't there, a spot on
// the Needs you screen for an agent that doesn't need you.
func TestDeck_Places(t *testing.T) {
	b, st := newDeckBus(t, DeckParts{})
	if _, err := run[agentmove.AgentMoveCommand, Done](t, b, agentmove.AgentMoveCommand{AgentID: "a1", Slot: 7, Caller: socket}); err != nil {
		t.Fatal(err)
	}
	if e, _ := st.Get("a1"); e.A.Slot != 7 {
		t.Errorf("slot %d", e.A.Slot)
	}
	if _, err := run[agentmove.AgentMoveCommand, Done](t, b, agentmove.AgentMoveCommand{AgentID: "zz", Slot: 1, Caller: socket}); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("move nobody: %v", err)
	}
	for id, want := range map[string]error{"zz": apperrors.ErrAgentNotFound, "b2": apperrors.ErrConflict} {
		_, err := run[agentattention.AgentAttentionCommand, Done](t, b, agentattention.AgentAttentionCommand{AgentID: id, Spot: 2, Caller: socket})
		if !errors.Is(err, want) {
			t.Errorf("attention %s: %v", id, err)
		}
	}
}

// Hats: by folder and by agent, the shape required, unknown hats refused,
// and none to set without a book.
func TestDeck_Hats(t *testing.T) {
	book := &hats.Book{Path: filepath.Join(t.TempDir(), "config.json")}
	b, _ := newDeckBus(t, DeckParts{Hats: book})
	if _, err := run[hatset.AgentHatSetCommand, Done](t, b, hatset.AgentHatSetCommand{AgentID: "a1", Shape: "cap", Caller: socket}); err != nil {
		t.Fatal(err)
	}
	l, err := bus.Ask[hatlist.HatListQuery, HatList](context.Background(), b, hatlist.HatListQuery{Caller: device("desk-viewer", access.View)})
	if err != nil || l.Overrides["/work/docs"].Shape != "cap" || len(l.Shapes) == 0 {
		t.Errorf("%+v %v", l, err)
	}
	for _, c := range []struct {
		name string
		cmd  hatset.HatSetCommand
		want error
	}{
		{"no shape", hatset.HatSetCommand{Folder: "/work/docs", Caller: socket}, apperrors.ErrInvalid},
		{"unknown hat", hatset.HatSetCommand{Folder: "/work/docs", Shape: "sombrero", Caller: socket}, apperrors.ErrInvalid},
		{"auto", hatset.HatSetCommand{Folder: "/work/docs", Auto: true, Caller: socket}, nil},
	} {
		if _, err := run[hatset.HatSetCommand, Done](t, b, c.cmd); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := run[hatset.AgentHatSetCommand, Done](t, b, hatset.AgentHatSetCommand{AgentID: "b2", Shape: "cap", Caller: socket}); !errors.Is(err, apperrors.ErrInvalid) ||
		err.Error() != "this agent has no working folder" {
		t.Errorf("no folder: %v", err)
	}
	none, _ := newDeckBus(t, DeckParts{})
	if _, err := run[hatset.HatSetCommand, Done](t, none, hatset.HatSetCommand{Folder: "/work/docs", Shape: "cap", Caller: socket}); !errors.Is(err, apperrors.ErrUnavailable) {
		t.Errorf("no book: %v", err)
	}
}

// Pets: a ready egg hatches; one that isn't ready, or pets off, is a
// conflict; any other failure comes back as it is.
func TestDeck_Hatch(t *testing.T) {
	b, _ := newDeckBus(t, DeckParts{Pets: fakePets{}})
	off, _ := newDeckBus(t, DeckParts{})
	hatch := func(b *bus.Bus, id string) error {
		_, err := run[pethatch.PetHatchCommand, Done](t, b, pethatch.PetHatchCommand{AgentID: id, Caller: socket})
		return err
	}
	if err := hatch(b, "a1"); err != nil {
		t.Error(err)
	}
	if err := hatch(b, "b2"); !errors.Is(err, apperrors.ErrConflict) {
		t.Errorf("not ready: %v", err)
	}
	if err := hatch(b, "zz"); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("nobody: %v", err)
	}
	if err := hatch(off, "a1"); !errors.Is(err, apperrors.ErrConflict) || err.Error() != "Agent pets is off" {
		t.Errorf("off: %v", err)
	}
}

// The magic trick: only the receiver takes; the receiver and this computer
// give back, the dashboard and a device named "local" give back nothing.
func TestDeck_MagicTrick(t *testing.T) {
	m := &fakeStash{on: true, giver: "desk-viewer", receiver: "desk-panel", giverHas: []string{"a1", "b2"}}
	b, _ := newDeckBus(t, DeckParts{Magic: m})
	take := func(c stashtake.StashTakeCommand) error {
		_, err := run[stashtake.StashTakeCommand, Done](t, b, c)
		return err
	}
	if err := take(stashtake.StashTakeCommand{All: true, Caller: device("desk-panel", access.Act)}); err != nil {
		t.Fatal(err)
	}
	if m.holder != "desk-panel" || !reflect.DeepEqual(m.held, []string{"a1", "b2"}) || m.expired != 1 {
		t.Errorf("took %+v", m)
	}
	if err := take(stashtake.StashTakeCommand{IDs: []string{"a1"}, Caller: device("desk-viewer", access.Act)}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("the giver took: %v", err)
	}
	for _, by := range []access.Caller{web, device("local", access.Admin)} {
		m.held = []string{"a1"}
		if err := take(stashtake.StashTakeCommand{IDs: []string{}, Caller: by}); err != nil || len(m.held) != 1 {
			t.Errorf("%s gave back: %v %v", by, err, m.held)
		}
	}
	if err := take(stashtake.StashTakeCommand{IDs: []string{}, Caller: socket}); err != nil || len(m.held) != 0 {
		t.Errorf("this computer couldn't give back: %v %v", err, m.held)
	}
	view := func(by access.Caller) {
		run[magicview.MagicViewCommand, Done](t, b, magicview.MagicViewCommand{IDs: []string{"b2"}, Caller: by})
	}
	view(device("desk-panel", access.Act))
	if m.shows != nil {
		t.Error("the receiver set what the giver shows")
	}
	view(device("desk-viewer", access.Act))
	if !reflect.DeepEqual(m.shows, []string{"b2"}) {
		t.Errorf("shows %v", m.shows)
	}
	m.on = false
	if err := take(stashtake.StashTakeCommand{All: true, Caller: device("desk-panel", access.Act)}); !errors.Is(err, apperrors.ErrConflict) {
		t.Errorf("off: %v", err)
	}
}

// What the controller adds (sessions, restore, hand over) is there when it
// can, and says it isn't otherwise.
func TestDeck_ControllerExtras(t *testing.T) {
	x := &fakeExtras{}
	b, _ := newDeckBus(t, DeckParts{Live: x, Restore: x, Handoff: x})
	none, _ := newDeckBus(t, DeckParts{})
	if _, err := run[sessionadd.SessionAddCommand, Done](t, b, sessionadd.SessionAddCommand{SessionID: "s1", Slot: -1, Caller: socket}); err != nil {
		t.Error(err)
	}
	if got, err := run[sessionsrestore.SessionsRestoreCommand, any](t, b, sessionsrestore.SessionsRestoreCommand{IDs: []string{"a1"}, Caller: socket}); err != nil || !reflect.DeepEqual(got, []string{"a1"}) {
		t.Errorf("restore %v %v", got, err)
	}
	if id, err := run[agenthandoff.AgentHandoffCommand, string](t, b, agenthandoff.AgentHandoffCommand{AgentID: "a1", Account: "work", Caller: socket}); err != nil || id != "a1" {
		t.Errorf("handoff %q %v", id, err)
	}
	if got, _ := bus.Ask[sessionlist.SessionListQuery, any](context.Background(), b, sessionlist.SessionListQuery{Caller: socket}); !reflect.DeepEqual(got, []string{"s1"}) {
		t.Errorf("sessions %v", got)
	}
	if !reflect.DeepEqual(x.calls, []string{"add s1", "handoff a1 work"}) {
		t.Errorf("%q", x.calls)
	}
	for name, err := range map[string]error{
		"add":     second(run[sessionadd.SessionAddCommand, Done](t, none, sessionadd.SessionAddCommand{SessionID: "s1", Caller: socket})),
		"restore": second(run[sessionsrestore.SessionsRestoreCommand, any](t, none, sessionsrestore.SessionsRestoreCommand{Caller: socket})),
		"handoff": second(run[agenthandoff.AgentHandoffCommand, string](t, none, agenthandoff.AgentHandoffCommand{AgentID: "a1", Account: "work", Caller: socket})),
	} {
		if !errors.Is(err, apperrors.ErrUnavailable) {
			t.Errorf("%s without it: %v", name, err)
		}
	}
	if got, _ := bus.Ask[sessionlist.SessionListQuery, any](context.Background(), none, sessionlist.SessionListQuery{Caller: socket}); !reflect.DeepEqual(got, []any{}) {
		t.Errorf("no sessions: %v", got)
	}
}

func second[R any](_ R, err error) error { return err }

// Hand over waits for the agent's lock; moving it, a hat or a pet don't.
func TestDeck_Locks(t *testing.T) {
	locked := map[string]bool{}
	b, _ := newDeckBus(t, DeckParts{})
	for _, m := range b.Messages() {
		if _, aimed := m.(bus.Aimed); !aimed {
			continue
		}
		_, free := m.(bus.Unlocked)
		locked[m.Name()] = !free
	}
	want := map[string]bool{
		"POST /v1/agents/{id}/move": false, "POST /v1/agents/{id}/attention": false, "POST /v1/agents/{id}/hat": false,
		"POST /v1/agents/{id}/pet/hatch": false, "POST /v1/agents/{id}/handoff": true,
	}
	if !reflect.DeepEqual(locked, want) {
		t.Errorf("%v", locked)
	}
}

// touches says whether f tells every screen the state changed (Touch).
func touches(st *store.Store, f func()) bool {
	c, stop := st.Subscribe()
	defer stop()
	f()
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// A hat, a hatch and a take change what the screens show: each tells them.
func TestDeck_TellsTheScreens(t *testing.T) {
	book := &hats.Book{Path: filepath.Join(t.TempDir(), "config.json")}
	m := &fakeStash{on: true, giver: "desk-viewer", receiver: "desk-panel", giverHas: []string{"a1"}}
	b, st := newDeckBus(t, DeckParts{Hats: book, Pets: fakePets{}, Magic: m})
	for name, f := range map[string]func() error{
		"hat by folder": func() error {
			return second(run[hatset.HatSetCommand, Done](t, b, hatset.HatSetCommand{Folder: "/work/docs", Shape: "cap", Caller: socket}))
		},
		"hat by agent": func() error {
			return second(run[hatset.AgentHatSetCommand, Done](t, b, hatset.AgentHatSetCommand{AgentID: "a1", Shape: "crown", Caller: socket}))
		},
		"hatch": func() error {
			return second(run[pethatch.PetHatchCommand, Done](t, b, pethatch.PetHatchCommand{AgentID: "a1", Caller: socket}))
		},
		"take": func() error {
			return second(run[stashtake.StashTakeCommand, Done](t, b, stashtake.StashTakeCommand{All: true, Caller: device("desk-panel", access.Act)}))
		},
	} {
		var err error
		if !touches(st, func() { err = f() }) || err != nil {
			t.Errorf("%s didn't tell the screens: %v", name, err)
		}
	}
}

// The defaults: with no hats book the list still has an empty set of
// overrides (JSON {}, not null); with pets off an unknown agent is still
// not found.
func TestDeck_Defaults(t *testing.T) {
	b, _ := newDeckBus(t, DeckParts{})
	l, err := bus.Ask[hatlist.HatListQuery, HatList](context.Background(), b, hatlist.HatListQuery{Caller: socket})
	if err != nil || l.Overrides == nil {
		t.Errorf("hats with no book: %+v %v", l, err)
	}
	if _, err := run[pethatch.PetHatchCommand, Done](t, b, pethatch.PetHatchCommand{AgentID: "zz", Caller: socket}); !errors.Is(err, apperrors.ErrAgentNotFound) {
		t.Errorf("hatch nobody with pets off: %v", err)
	}
}
