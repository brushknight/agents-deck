// Package demo is the demo deck: the deck's own store, read model and rules,
// with in-memory adapters (infrastructure/memory) where a real deck has
// files and tmux, and a scripted session source (infrastructure/scripted)
// where it has Claude's hooks and transcripts. Nothing here reaches a real
// agent, terminal, Keychain or the data folder.
package demo

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/scripted"
)

// Demo is the demo deck's controller: what the transports ask of the
// agents, done the way the real deck does it (the same rules, typed into a
// terminal), on simulated agents.
type Demo struct {
	St *store.Store
	// Still keeps the fleet as the fixture has it (scripted.Still), for
	// tests that check the order by activity.
	Still bool
	// Steady keeps everything on the deck (scripted.Steady). Set by a
	// dataset file ("steady": true).
	Steady bool
	// Name is the deck name a dataset file asks for ("" = the usual one).
	Name string

	// Now is the clock (nil: time.Now), Rand the fleet's chance (nil: a
	// new one when Run starts) and Sleep the wait between a restart's steps
	// (nil: time.Sleep): tests set them to play the deck at their pace.
	Now   func() time.Time
	Rand  *rand.Rand
	Sleep func(time.Duration)

	once        sync.Once
	script      *scripted.Script
	term        *memory.Terminal    // the simulated agents' terminals
	transcripts *memory.Transcripts // their stand-in transcripts (restart.go)
	restarts    agentsvc.Restarts   // agents with a restart under way (restart.go)
	tmu         sync.Mutex
	started     map[string]bool // agents with a terminal
}

// Load fills st with the built-in fleet.
func Load(st *store.Store) (*Demo, error) { return LoadOn(st, nil) }

// LoadOn is Load on the clock now (nil: time.Now): a test plays the deck
// at its own pace.
func LoadOn(st *store.Store, now func() time.Time) (*Demo, error) {
	s, err := scripted.Builtin()
	if err != nil {
		return nil, err
	}
	return play(st, s, now), nil
}

// LoadFile fills st with the fleet of the dataset at path.
func LoadFile(st *store.Store, path string) (*Demo, error) { return LoadFileOn(st, path, nil) }

// LoadFileOn is LoadFile on the clock now (nil: time.Now).
func LoadFileOn(st *store.Store, path string, now func() time.Time) (*Demo, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := scripted.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return play(st, s, now), nil
}

// play puts the script's fleet on the deck, each agent with a terminal.
func play(st *store.Store, s *scripted.Script, now func() time.Time) *Demo {
	d := &Demo{St: st, Steady: s.Steady, Name: s.Name, Now: now, script: s}
	at := d.now()
	for _, a := range s.Fleet(at) {
		st.Add(&sessions.Entry{A: a.Agent})
		st.Update(a.Agent.ID, a.Settle.Apply)
		d.terminal(a.Agent.ID)
	}
	return d
}

// parts makes what a Demo built without Load lacks (tests build one around
// a store of their own): an empty script, the terminal and transcripts.
func (d *Demo) parts() {
	d.once.Do(func() {
		if d.script == nil {
			d.script, _ = scripted.Parse([]byte(`{"agents": [{"id": "none", "status": "idle"}]}`))
		}
		d.term, d.transcripts = &memory.Terminal{}, &memory.Transcripts{}
	})
}

func (d *Demo) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

// terminal is the agent's terminal, started the first time the deck needs
// it: every demo agent has one.
func (d *Demo) terminal(id string) terminal.Handle {
	d.parts()
	d.tmu.Lock()
	defer d.tmu.Unlock()
	if !d.started[id] {
		if d.started == nil {
			d.started = map[string]bool{}
		}
		d.term.Start(id, "")
		d.started[id] = true
	}
	return terminal.Handle{ID: id}
}

// heard is what the agent's terminal got since the deck last looked, as the
// agent takes it (scripted.Script.Heard).
func (d *Demo) heard(e *sessions.Entry) bool {
	return d.script.Heard(d.term.Got(e.A.ID), d.now()).Apply(e)
}

// Hat is the hat a dataset file gives the agents working in cwd (nil: it
// names none, so the usual hat applies).
func (d *Demo) Hat(cwd string) *model.Hat {
	d.parts()
	return d.script.Hat(cwd)
}

// Run moves the fleet every scripted.Every until ctx ends.
func (d *Demo) Run(ctx context.Context) {
	if d.Rand == nil {
		d.Rand = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	tick := time.NewTicker(scripted.Every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		d.Tick()
	}
}

// Tick is one move of the fleet, at the clock's time.
func (d *Demo) Tick() {
	d.parts()
	pace := scripted.Busy
	switch {
	case d.Still:
		pace = scripted.Still
	case d.Steady:
		pace = scripted.Steady
	}
	d.St.Each(d.script.Tick(pace, d.Rand, d.now()).Apply)
}

// Answer types the chosen option into the agent's terminal, as the real
// deck does, and the agent goes on by the deck's rule (agent.AfterAnswer).
func (d *Demo) Answer(id, promptID, key string) error {
	if _, ok := d.St.Get(id); !ok {
		return apperrors.ErrAgentNotFound
	}
	h := d.terminal(id)
	var err error
	ok := d.St.Update(id, func(e *sessions.Entry) bool {
		var o model.Option
		if o, err = agent.CheckTypedAnswer(e.A.Status, e.A.Waiting, promptID, key); err != nil {
			return false
		}
		if err = d.term.Send(h, key); err != nil {
			return false
		}
		e.Apply(agent.AfterAnswer(o.Label, false)) // no demo agent shows an arrow-key menu
		d.heard(e)
		return true
	})
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	return err
}

// Focus shows the agent's terminal and marks it the focused one.
func (d *Demo) Focus(id string) error {
	if _, ok := d.St.Get(id); !ok {
		return apperrors.ErrAgentNotFound
	}
	if err := d.term.Focus(d.terminal(id)); err != nil {
		return err
	}
	d.St.Each(func(e *sessions.Entry) bool {
		f := e.A.ID == id
		if e.A.Focused == f && !(f && e.A.Unseen) {
			return false
		}
		e.A.Focused, e.A.Attached = f, e.A.Attached || f
		if f {
			e.A.Unseen = false
		}
		return true
	})
	return nil
}

// Interrupt sends Esc to the agent's terminal: by the deck's rule a working
// or asking agent stops (agent.EscapeStops), and the simulated agent ends
// its turn where it is.
func (d *Demo) Interrupt(id string) error {
	if _, ok := d.St.Get(id); !ok {
		return apperrors.ErrAgentNotFound
	}
	h := d.terminal(id)
	var err error
	if !d.St.Update(id, func(e *sessions.Entry) bool {
		if err = d.term.Send(h, "", terminal.Escape); err != nil {
			return false
		}
		if agent.EscapeStops(e.A.Status) {
			e.Apply(agent.Done)
		}
		d.heard(e)
		return true
	}) {
		return apperrors.ErrAgentNotFound
	}
	return err
}

// Type types the prompt in now, also while the agent works: its own queue
// takes it.
func (d *Demo) Type(id, text string) error {
	return d.take(id, text, prompt.Type)
}

// Prompt types a new task into the agent's terminal: it starts on it.
func (d *Demo) Prompt(id, text string, interrupt bool) error {
	how := prompt.Now
	if interrupt {
		how = prompt.Interrupt
	}
	return d.take(id, text, how)
}

// take checks the deck's prompt rule, types the prompt (a paste, then
// Enter) and plays the agent taking it, in one step: two prompts at once
// can't both find it idle.
func (d *Demo) take(id, text string, how prompt.SendMode) error {
	if _, ok := d.St.Get(id); !ok {
		return apperrors.ErrAgentNotFound
	}
	h := d.terminal(id)
	err := apperrors.ErrAgentNotFound
	d.St.Update(id, func(e *sessions.Entry) bool {
		if _, err = agent.CanTakePrompt(target(*e), how); err != nil {
			return false
		}
		if err = d.term.Paste(h, text); err == nil {
			err = d.term.Send(h, "", terminal.Enter)
		}
		if err != nil {
			return false
		}
		return d.heard(e)
	})
	return err
}

// target is what the prompt rule reads of a demo agent. The demo keeps
// every agent's status, so it is always trusted.
func target(e sessions.Entry) agent.Target {
	return agent.Target{Status: e.A.Status, Tool: e.A.Tool, Trusted: true, ReadOnly: e.A.External && e.A.App == ""}
}

func (d *Demo) Resume(id string) error {
	if !d.St.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Done); e.A.Resumable = false; return true }) {
		return apperrors.ErrAgentNotFound
	}
	return nil
}

// RestoreJSON brings back the demo agents lost with the tmux server: the
// ones listed, or all of them (POST /v1/restore).
func (d *Demo) RestoreJSON(ids []string) any {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	out := []agentsvc.RestoreResult{}
	for _, e := range d.St.Entries() {
		if len(ids) > 0 && !want[e.A.ID] {
			continue
		}
		delete(want, e.A.ID)
		if !e.A.Lost {
			if len(ids) > 0 {
				out = append(out, agentsvc.RestoreResult{ID: e.A.ID, Title: e.A.Title, Action: "failed", Error: "not lost with the tmux server"})
			}
			continue
		}
		d.St.Update(e.A.ID, func(x *sessions.Entry) bool {
			x.Apply(agent.Done)
			x.A.Lost, x.A.Resumable = false, false
			return true
		})
		out = append(out, agentsvc.RestoreResult{ID: e.A.ID, Title: e.A.Title, Action: "resumed"})
	}
	for _, id := range ids {
		if want[id] {
			out = append(out, agentsvc.RestoreResult{ID: id, Action: "failed", Error: "no such agent"})
		}
	}
	return out
}

// Dismiss stops the agent's terminal and takes it off the deck.
func (d *Demo) Dismiss(id string) error {
	if _, ok := d.St.Get(id); !ok {
		return apperrors.ErrAgentNotFound
	}
	_ = d.term.Kill(d.terminal(id))
	d.tmu.Lock()
	delete(d.started, id)
	d.tmu.Unlock()
	if !d.St.Remove(id) {
		return apperrors.ErrAgentNotFound
	}
	return nil
}
