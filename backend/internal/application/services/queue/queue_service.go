// Package queue is the service behind prompts and the deck's prompt queue:
// a prompt typed in now, typed ahead, or kept for a busy agent ("mode":
// "queue") and typed in once the agent's turn ends (its status goes idle).
// One at a time: after each, the next waits until the turn that prompt
// started has ended too. An agent waiting on a question or permission holds
// its queue (nothing is ever answered for you); it goes on once the question
// is answered and the turn ends. Every prompt goes in through the
// controller's Prompter, under the agent's lock.
package queue

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	queuefile "github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	queuerule "github.com/brushknight/agents-deck/backend/internal/domain/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
)

// Holder says whether the computer is too busy for work that can wait
// (the CPU guard).
type Holder interface {
	Holding() (bool, string)
}

// Audit writes what the queue did with a prompt.
type Audit interface {
	Log(devices.AuditEntry)
}

// Timing is how the queue paces itself.
type Timing struct {
	Tick time.Duration // how often the queue is looked at besides every change
	// TurnWait: how long a delivered prompt may take to start a turn (the
	// agent leaves idle). For an agent whose status the deck trusts, a
	// prompt that starts no turn by then wasn't taken: it goes back to the
	// queue, which holds. For other tools the next one goes then.
	TurnWait time.Duration
	Retry    time.Duration // after a prompt couldn't be typed in, when to try again
	Gone     time.Duration // off the deck before the agent's queue is dropped
}

// Parts is what the service works on. Read on every call, so a part wired
// later (or switched off) counts.
type Parts struct {
	Queue   *queuefile.Queue // nil: queueing prompts is not available
	Store   *store.Store
	Prompts controller.Prompter // nil: sending prompts is not available
	Typer   controller.Typer    // nil: typing ahead is not available
	Locks   *agentlock.Locks    // the agent locks the bus takes; nil: the Prompter locks
	Guard   Holder              // nil: never held
	Audit   Audit               // nil: no audit lines
	Timing  Timing
	Now     func() time.Time // the clock
}

// Service runs prompts and the queue. Its marks live in Marks, which the
// caller keeps across calls.
type Service struct {
	m     *Marks
	parts func() Parts
}

// New is the service over the marks m and the parts parts gives.
func New(m *Marks, parts func() Parts) *Service { return &Service{m: m, parts: parts} }

// Register puts the prompt and queue commands and the queue query on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Prompt)
	bus.Register(b, s.Cancel)
	bus.Register(b, s.List)
}

// Sent is what a prompt became: typed in now, or kept in the queue at
// Position with ID ("mode": "queue" only). Other modes return the zero
// value.
type Sent struct {
	Now      bool
	Queued   bool
	ID       string
	Position int
	Front    bool
	// CPUHeld: it was kept while the CPU guard holds queued prompts, so it
	// waits for the computer to be calm (or Send them now) even if the
	// agent is idle.
	CPUHeld bool
}

// Queued is one prompt waiting for an agent, its text redacted.
type Queued struct {
	ID, Text, By string
	QueuedAt     time.Time
}

// Marks is the queue's bookkeeping, per agent.
type Marks struct {
	settleMu sync.Mutex // one settle at a time
	mu       sync.Mutex
	restored bool                 // the first settle after the start has run
	sent     map[string]sentMark  // the last prompt typed in, until its turn ends
	held     map[string]heldMark  // agents whose queue holds (see heldMark)
	retry    map[string]time.Time // typing failed: not before then
	missing  map[string]time.Time // off the deck since
	unsaved  map[string]unsaved   // by prompt id: a put-back or done-mark not saved yet
	// clean: agents whose input box may hold a queued prompt pasted without
	// Enter (a crash or a failed send), by agent: the lines to empty before
	// the next prompt is typed, whichever it is (CleanHeldPrompter). In
	// memory only.
	clean map[string]int
	// own: the agent locks a prompt takes when the bus's aren't wired
	// (Parts.Locks nil), so checking an agent, typing in and marking the
	// prompt in flight still happen one prompt at a time.
	own agentlock.Locks
}

type sentMark struct {
	since time.Time // the agent's statusSince when it was typed in (idle since then)
	at    time.Time
	item  queuefile.Item // what was typed: back to the queue if it starts no turn
	// direct: typed in at once by a queue-mode prompt (nothing was waiting),
	// so it isn't in the file. A queued prompt sent right after it waits for
	// its turn; if it starts none, nothing comes back and nothing holds.
	direct bool
}

// unsaved: what the file should say about a sent prompt, and doesn't yet
// because the save failed. Settle tries again on every pass.
type unsaved struct {
	item  queuefile.Item
	back  bool // back to the queue; else done
	start bool // found at the start: held once put back
}

// heldMark: an agent's queue holds because the last prompt typed into it
// started no turn (it may have gone to a question or a picker the deck read
// as idle), or because the deck stopped while it typed one in. It holds
// until the agent's status moves (a turn ran, or the question was
// answered), never on a timer: typing more into the same state would lose
// those too.
type heldMark struct {
	since time.Time // the agent's statusSince when it was held (zero: not seen yet)
	why   string
}

// Why a queue holds, for list_queue and the agent's details.
const (
	HeldNotTaken = "the last queued prompt typed in started no turn (it may have gone to a question or a picker); the queue goes on once the agent's status changes"
	HeldStopped  = "the deck stopped while it typed in the last queued prompt, before Enter; that prompt is first in the queue again, and the queue goes on once the agent's status changes; the deck empties the agent's input box first, where its terminal can"
)

// dirty notes that text may sit in agent id's input box without Enter
// (call with d.mu held).
func (d *Marks) dirty(id, text string) {
	d.clean[id] = max(d.clean[id], strings.Count(text, "\n")+1)
}

// lines is how many lines of agent id's input box to empty before the next
// prompt is typed (0: none).
func (d *Marks) lines(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	return d.clean[id]
}

// typed notes what typing text into agent id did to its input box: Enter
// went, so it is empty; or the text went in without Enter, so the next
// prompt empties it first. A send refused before any key left nothing.
func (d *Marks) typed(id, text string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	switch {
	case err == nil:
		delete(d.clean, id) // Enter went: the box is empty
	case errors.Is(err, apperrors.ErrTypedPartly):
		d.dirty(id, text)
	}
}

// HeldWhy is why agent id's queue holds ("": it doesn't).
func (d *Marks) HeldWhy(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	return d.held[id].why
}

// InFlight: a prompt was typed in and its turn hasn't ended yet, or the
// queue holds: a new prompt waits in the queue rather than being typed into
// the same state.
func (d *Marks) InFlight(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	_, sent := d.sent[id]
	_, held := d.held[id]
	for _, u := range d.unsaved {
		if u.item.Agent == id && u.back {
			return true
		}
	}
	return sent || held
}

// typedIn: a prompt was typed in and its turn hasn't started yet (the
// queue holding doesn't count).
func (d *Marks) typedIn(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	_, sent := d.sent[id]
	return sent
}

func (d *Marks) init() {
	if d.sent == nil {
		d.sent = map[string]sentMark{}
		d.retry, d.missing = map[string]time.Time{}, map[string]time.Time{}
		d.held, d.unsaved = map[string]heldMark{}, map[string]unsaved{}
		d.clean = map[string]int{}
	}
}

// unsave notes that the file doesn't say yet what became of it (call with
// d.mu held).
func (d *Marks) unsave(it queuefile.Item, back bool, err error) {
	d.unsaved[it.ID] = unsaved{item: it, back: back}
	log.Printf("queue %s: %s: saving what became of it failed, trying again: %v", it.Agent, it.ID, err)
}

func (p Parts) now() time.Time { return p.Now() }

func (p Parts) holding() bool {
	if p.Guard == nil {
		return false
	}
	held, _ := p.Guard.Holding()
	return held
}

// promptHeld types text in while the caller holds the agent's lock.
func promptHeld(p controller.Prompter, id, text string, interrupt bool) error {
	if h, ok := p.(controller.HeldPrompter); ok {
		return h.PromptHeld(id, text, interrupt)
	}
	return p.Prompt(id, text, interrupt)
}

// lock takes the agent's lock for typing, as the bus would. With nil Locks
// the Prompter locks by itself as it types, so this takes the service's own
// lock for the agent: a prompt's check, typing and in-flight mark still go
// one prompt at a time.
func (s *Service) lock(ctx context.Context, p Parts, id string) (func(), error) {
	if p.Locks == nil {
		return bus.Lock(ctx, &s.m.own, id)
	}
	return bus.Lock(ctx, p.Locks, id)
}

// promptLocked types text in with the lock taken by lock. With lines > 0
// the agent's input box may hold text the queue left there: it is emptied
// first (lines lines), where the Prompter can. Under the held lock only
// PromptCleanHeld may do that: PromptClean takes the lock itself.
func (p Parts) promptLocked(id, text string, lines int) error {
	if p.Locks == nil {
		if cp, ok := p.Prompts.(controller.CleanPrompter); ok && lines > 0 {
			return cp.PromptClean(id, text, lines)
		}
		return p.Prompts.Prompt(id, text, false)
	}
	if cp, ok := p.Prompts.(controller.CleanHeldPrompter); ok && lines > 0 {
		return cp.PromptCleanHeld(id, text, lines)
	}
	return promptHeld(p.Prompts, id, text, false)
}

// settle waits, holding no lock, until an agent that has just started can
// take typing, where the Prompter knows (controller.Settler).
func (p Parts) settle(id string) {
	if st, ok := p.Prompts.(controller.Settler); ok {
		st.Settle(id)
	}
}

// settling: the agent has just started and may not take typing yet.
func (p Parts) settling(id string) bool {
	st, ok := p.Prompts.(controller.Settler)
	return ok && st.Settling(id)
}

// hold takes the agent's lock for the queue worker, with no deadline (nil
// Locks: the Prompter locks by itself, and this holds nothing).
func (p Parts) hold(id string) (unlock func()) {
	if p.Locks == nil {
		return func() {}
	}
	return p.Locks.Lock(id)
}

// waitable: the agent is busy in a way that ends by itself (or with your answer).
func waitable(err error) bool {
	return errors.Is(err, apperrors.ErrAgentBusy) || errors.Is(err, apperrors.ErrAgentAsking) || errors.Is(err, apperrors.ErrAgentStarting)
}

// lasting: the prompt can never go in, so keeping it would help nothing
// (the agent is gone or has exited, or the deck can't type into it).
func lasting(err error) bool {
	return errors.Is(err, apperrors.ErrAgentNotFound) || errors.Is(err, apperrors.ErrAgentExited) || errors.Is(err, apperrors.ErrReadOnly)
}

// ---- the commands ------------------------------------------------------------

// Prompt sends the agent a prompt. The bus holds the agent's lock, except
// in queue mode (see enqueue).
func (s *Service) Prompt(ctx context.Context, c agentprompt.AgentPromptCommand) (Sent, error) {
	p := s.parts()
	if p.Prompts == nil {
		return Sent{}, apperrors.ErrNoPrompts
	}
	switch c.Mode {
	case prompt.Queue:
		return s.enqueue(ctx, p, c)
	case prompt.Type:
		if p.Typer == nil {
			return Sent{}, apperrors.ErrNoTypeAhead
		}
	}
	// The bus leaves the agent's lock to this (Locked): an agent that has
	// just started may need a few seconds before it takes typing, and that
	// wait holds no lock. The prompt checks the agent again under the lock.
	if c.Mode != prompt.Interrupt {
		p.settle(c.AgentID)
	}
	unlock, err := s.lock(ctx, p, c.AgentID)
	if err != nil {
		return Sent{}, err
	}
	defer unlock()
	if c.Mode == prompt.Type {
		if h, ok := p.Typer.(controller.HeldPrompter); ok && p.Locks != nil {
			return Sent{}, h.TypeHeld(c.AgentID, c.Text)
		}
		return Sent{}, p.Typer.Type(c.AgentID, c.Text)
	}
	// now: the agent stays idle until the turn of a prompt typed in just
	// before starts, so the status alone would let this one in on top of
	// it. Only where the deck sees the agent's turns, and the queue follows
	// them (Deliver lets the mark go).
	var e sessions.Entry
	ok := false
	if p.Store != nil && p.Queue != nil {
		e, ok = p.Store.Get(c.AgentID)
	}
	watched := ok && c.Mode == prompt.Now && queuerule.Trusts(e.A)
	if watched && s.m.typedIn(c.AgentID) {
		return Sent{}, apperrors.ErrPromptInFlight
	}
	if p.Locks == nil {
		err = p.Prompts.Prompt(c.AgentID, c.Text, c.Mode == prompt.Interrupt)
	} else {
		err = promptHeld(p.Prompts, c.AgentID, c.Text, c.Mode == prompt.Interrupt)
	}
	if err == nil && watched && e.A.Status == model.Idle {
		// In flight until its turn starts, as a queue-mode prompt typed in
		// at once: a now or queue prompt right after it doesn't go in too.
		s.m.mu.Lock()
		s.m.init()
		s.m.sent[c.AgentID] = sentMark{since: e.A.StatusSince, at: p.now(), direct: true}
		s.m.mu.Unlock()
	}
	return Sent{}, err
}

// enqueue is a prompt sent with "mode": "queue": typed in now when the
// agent is idle and nothing waits before it, else kept (always, with Keep). Only the typing
// takes the agent's lock (bounded as the bus bounds it); a prompt that is
// only kept goes in the queue at once, whatever holds the agent.
func (s *Service) enqueue(ctx context.Context, p Parts, c agentprompt.AgentPromptCommand) (Sent, error) {
	if p.Queue == nil {
		return Sent{}, apperrors.ErrNoQueue
	}
	id, by := c.AgentID, c.Caller.String()
	// While the CPU guard holds, an MCP client's prompt waits in the queue
	// even for an idle agent; what a person sends goes in at once.
	mcpHeld := p.holding() && c.Caller.Kind == access.KindToken
	s.Settle(true)
	first := func() bool { return p.Queue.Count(id) == 0 && !s.m.InFlight(id) && !mcpHeld && !c.Keep }
	tried := false
	if first() {
		p.settle(id) // before the lock: see Prompt
		unlock, err := s.lock(ctx, p, id)
		if err != nil {
			return Sent{}, err
		}
		if first() { // still nothing before it, now that the agent is ours
			tried = true
			e, _ := p.Store.Get(id)
			err := p.promptLocked(id, c.Text, s.m.lines(id))
			s.m.typed(id, c.Text, err)
			if err == nil {
				// Its turn hasn't started yet: a prompt queued right after
				// waits for it, rather than going in at once too.
				s.m.mu.Lock()
				s.m.init()
				s.m.sent[id] = sentMark{since: e.A.StatusSince, at: p.now(), direct: true}
				s.m.mu.Unlock()
				unlock()
				return Sent{Now: true}, nil
			}
			unlock()
			switch {
			case waitable(err):
			case lasting(err):
				return Sent{}, err
			default:
				// Typing failed (tmux didn't answer, say): kept in the queue
				// like any other, and the worker tries again after a while.
				s.m.mu.Lock()
				s.m.init()
				s.m.retry[id] = p.now().Add(p.Timing.Retry)
				s.m.mu.Unlock()
				log.Printf("queue %s: typing it in at once failed, so it is queued and tried again in %s: %v", id, p.Timing.Retry, err)
			}
		} else {
			unlock()
		}
	}
	if !tried {
		e, ok := p.Store.Get(id)
		switch {
		case !ok:
			return Sent{}, apperrors.ErrAgentNotFound
		case e.A.Status == model.Exited:
			return Sent{}, apperrors.ErrAgentExited
		}
	}
	it, pos, err := p.Queue.Add(id, c.Text, by, c.Front)
	if err != nil {
		return Sent{}, err
	}
	where := "back"
	if c.Front {
		where = "front"
	}
	log.Printf("queue %s: %s queued %s (%d bytes, %s)", id, by, it.ID, len(c.Text), where)
	p.Store.Touch()
	return Sent{Queued: true, ID: it.ID, Position: pos, Front: c.Front, CPUHeld: p.holding()}, nil
}

// Cancel takes a queued prompt back before it is typed in.
func (s *Service) Cancel(_ context.Context, c queuecancel.QueueCancelCommand) (struct{}, error) {
	p := s.parts()
	if p.Queue == nil {
		return struct{}{}, apperrors.ErrNoQueueHere
	}
	_, ok, err := p.Queue.Cancel(c.AgentID, c.QueueID)
	switch {
	case err != nil:
		return struct{}{}, err
	case !ok:
		return struct{}{}, apperrors.ErrNoQueued
	}
	log.Printf("queue %s: %s cancelled %s", c.AgentID, c.Caller.String(), c.QueueID)
	p.Store.Touch()
	return struct{}{}, nil
}

// List is the prompts waiting for the agent, next first, their text
// redacted (they are typed in as sent).
func (s *Service) List(_ context.Context, q queuelist.QueueListQuery) ([]Queued, error) {
	p := s.parts()
	out := []Queued{}
	if p.Queue != nil {
		for _, it := range p.Queue.List(q.AgentID) {
			out = append(out, Queued{ID: it.ID, Text: redact.String(it.Text), By: it.By, QueuedAt: it.Queued})
		}
	}
	if _, ok := p.Store.Get(q.AgentID); !ok && len(out) == 0 {
		return nil, apperrors.ErrAgentNotFound
	}
	return out, nil
}

// ---- delivery ------------------------------------------------------------------

// Run types queued prompts in as their agents become idle, until ctx ends.
// Start it once, with the service.
func (s *Service) Run(ctx context.Context) {
	p := s.parts()
	if p.Queue == nil || p.Store == nil {
		return
	}
	ch, unsub := p.Store.Subscribe()
	defer unsub()
	tick := time.NewTicker(p.Timing.Tick)
	defer tick.Stop()
	for {
		s.Deliver(p.now())
		select {
		case <-ctx.Done():
			return
		case <-ch:
		case <-tick.C:
		}
	}
}

// Settle makes the queue file say what became of every prompt it marks as
// sent that the deck isn't following. On the first pass after a start,
// those are the prompts the service stopped on:
//
//   - one marked typed (Enter was pressed) is done: it is never typed again;
//   - one that isn't goes back to the front of its agent's queue, and the
//     queue holds until the agent's status moves, as it may have stopped
//     between paste and Enter.
//
// Later passes save a put-back or done-mark whose save failed. Only the
// delivery loop settles while it delivers; first is for enqueue, which
// settles only if no pass has yet.
func (s *Service) Settle(first bool) {
	p := s.parts()
	if p.Queue == nil {
		return
	}
	d := s.m
	d.settleMu.Lock()
	defer d.settleMu.Unlock()
	d.mu.Lock()
	d.init()
	if first && d.restored {
		d.mu.Unlock()
		return
	}
	start := !d.restored
	d.restored = true
	d.mu.Unlock()

	sent := p.Queue.Sent()
	d.mu.Lock()
	for id := range d.unsaved { // gone from the file meanwhile (dropped)
		if !slices.ContainsFunc(sent, func(it queuefile.Item) bool { return it.ID == id }) {
			delete(d.unsaved, id)
		}
	}
	d.mu.Unlock()
	// Newest first: put back in turn, the oldest ends up first in the queue.
	for i := len(sent) - 1; i >= 0; i-- {
		it := sent[i]
		d.mu.Lock()
		if m := d.sent[it.Agent]; !m.direct && m.item.ID == it.ID {
			d.mu.Unlock()
			continue // in flight: deliverOne follows it
		}
		u, known := d.unsaved[it.ID]
		if !known {
			u = unsaved{item: it, back: it.Typed == nil, start: start}
		}
		d.mu.Unlock()

		var err error
		if u.back {
			err = p.Queue.PutBack(u.item)
		} else {
			err = p.Queue.Done(u.item.ID)
		}
		d.mu.Lock()
		switch {
		case err != nil && !known:
			d.unsaved[it.ID] = u
			log.Printf("queue %s: %s: saving what became of it failed, trying again: %v", it.Agent, it.ID, err)
		case err == nil:
			delete(d.unsaved, it.ID)
		}
		if err == nil && u.start {
			if u.back {
				var since time.Time
				if e, ok := p.Store.Get(it.Agent); ok {
					since = e.A.StatusSince
				}
				d.held[it.Agent] = heldMark{since: since, why: HeldStopped}
				d.dirty(it.Agent, it.Text)
				log.Printf("queue %s: %s was being typed in when the deck stopped: first in the queue again, which holds until the agent's status changes", it.Agent, it.ID)
			} else {
				log.Printf("queue %s: %s was typed in before the deck stopped: done", it.Agent, it.ID)
			}
		}
		d.mu.Unlock()
	}
}

// Deliver types in the next queued prompt of every agent that is ready for
// it, unless the CPU guard holds them (the computer is busy). A prompt sent
// to an idle agent with an empty queue still goes in at once (enqueue).
func (s *Service) Deliver(now time.Time) {
	p := s.parts()
	if p.Queue == nil {
		return
	}
	s.Settle(false)
	waiting := p.Queue.Agents()
	d := s.m
	// An agent with a delivered prompt that hasn't started its turn is looked
	// at too, even with nothing left in its queue: a prompt that starts no
	// turn must come back, not be forgotten because it was the last one.
	d.mu.Lock()
	d.init()
	for id := range d.sent {
		if _, ok := waiting[id]; !ok {
			waiting[id] = 0
		}
	}
	// "Off the deck since" only counts while something waits for the agent:
	// an old mark would drop the queue of an agent that came back and left
	// again at once, instead of 10 minutes after it left.
	for id := range d.missing {
		if _, ok := waiting[id]; !ok {
			delete(d.missing, id)
		}
	}
	sent := make([]string, 0, len(d.sent))
	for id := range d.sent {
		sent = append(sent, id)
	}
	d.mu.Unlock()
	if len(waiting) == 0 || p.Prompts == nil {
		return
	}
	if p.holding() {
		// Nothing is typed while the computer is busy, but what became of a
		// prompt already typed in is still followed: its in-flight mark
		// clears when its turn runs, so a person's next prompt to an idle
		// agent still goes in at once.
		for _, id := range sent {
			if s.deliverOne(p, id, now, false) {
				p.Store.Touch()
			}
		}
		return
	}
	for id := range waiting {
		if s.deliverOne(p, id, now, true) {
			p.Store.Touch()
		}
	}
}

// deliverOne types in agent id's next prompt if it is ready (and typing);
// it reports whether the queue changed.
func (s *Service) deliverOne(p Parts, id string, now time.Time, typing bool) bool {
	d := s.m
	e, ok := p.Store.Get(id)
	d.mu.Lock()
	d.init()
	sent, isSent := d.sent[id]
	held, isHeld := d.held[id]
	dec := queuerule.Decide(
		queuerule.Agent{OnDeck: ok, Status: e.A.Status, Since: e.A.StatusSince, Trusted: queuerule.Trusts(e.A)},
		queuerule.Marks{Missing: d.missing[id], Sent: isSent, SentAt: sent.at, SentSince: sent.since,
			Held: isHeld, HeldSince: held.since, Retry: d.retry[id]},
		now, queuerule.Timing{TurnWait: p.Timing.TurnWait, Gone: p.Timing.Gone})
	if dec.NoteMissing {
		d.missing[id] = now
	}
	if ok {
		delete(d.missing, id)
	}
	switch dec.Step {
	case queuerule.Drop:
		// Forget the agent, so the next pass doesn't look at it again: a
		// delivered prompt kept in sent would bring it back every pass.
		delete(d.sent, id)
		delete(d.held, id)
		delete(d.retry, id)
		delete(d.missing, id)
		d.mu.Unlock()
		dropped, err := p.Queue.Drop(id)
		if err != nil {
			log.Printf("queue %s: dropping the queue of an agent that left: %v", id, err)
		}
		for _, it := range dropped {
			auditQueue(p, it, "drop queued prompt", auditGone, "the agent left the deck")
		}
		return isSent || len(dropped) > 0
	case queuerule.NotTaken:
		delete(d.sent, id)
		if sent.direct {
			// Typed in at once, not from the queue: nothing comes back and
			// nothing holds; the queue goes on as before.
			d.mu.Unlock()
			return false
		}
		// A question or picker the deck read as idle ate it. Back to the
		// front of the queue, which holds; typing the next one into the same
		// state would lose it too.
		d.held[id] = heldMark{since: e.A.StatusSince, why: HeldNotTaken}
		if err := p.Queue.PutBack(sent.item); err != nil {
			d.unsave(sent.item, true, err)
		}
		d.mu.Unlock()
		log.Printf("queue %s: %s started no turn: back in the queue, which holds until the agent's status changes", id, sent.item.ID)
		auditQueue(p, sent.item, "queued prompt not taken", auditNotTaken, "it started no turn; the queue holds")
		return true
	}
	if dec.Taken {
		delete(d.sent, id)
		if !sent.direct {
			if err := p.Queue.Done(sent.item.ID); err != nil {
				d.unsave(sent.item, false, err)
			}
		}
	}
	if dec.AdoptHold {
		d.held[id] = heldMark{since: e.A.StatusSince, why: held.why}
	}
	if dec.Lift {
		delete(d.held, id)
		log.Printf("queue %s: no longer held", id)
	}
	if dec.Step != queuerule.Deliver || !typing {
		d.mu.Unlock()
		return false
	}
	d.mu.Unlock()
	if p.settling(id) {
		// It has just started and may not take typing yet: a later pass
		// types it in, so this one doesn't wait for it and hold up the others.
		return false
	}

	it, ok := p.Queue.Next(id)
	if !ok {
		return false
	}
	// Marked as sent in the file before a key is typed, and as typed once
	// Enter is pressed: after a crash, Settle tells the two apart.
	ok, err := p.Queue.Send(it.ID, now)
	if err != nil {
		d.mu.Lock()
		d.retry[id] = now.Add(p.Timing.Retry)
		d.mu.Unlock()
		log.Printf("queue %s: %s not delivered: keeping it as sent failed: %v", id, it.ID, err)
		return false
	}
	if !ok {
		return false // cancelled in between
	}
	// The agent's lock is held from before the box's lines are read until
	// the sent mark is set: a queue-mode prompt sent meanwhile waits, then
	// sees this one in flight, rather than going in on top of it.
	unlock := p.hold(id)
	defer unlock()
	if d.InFlight(id) {
		// A queue-mode prompt went in at once while this one waited for the
		// agent: this one waits for that one's turn.
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := p.Queue.PutBack(it); err != nil {
			d.unsave(it, true, err)
		}
		log.Printf("queue %s: %s not delivered: a prompt went in at once meanwhile; back in the queue", id, it.ID)
		return false
	}
	err = p.promptLocked(id, it.Text, d.lines(id))
	d.typed(id, it.Text, err)
	if err == nil {
		// In flight before the file is told, and before the agent is let
		// go: a queue-mode prompt that gets the agent after this sees it
		// in flight and waits for its turn, wherever the unlock goes.
		d.mu.Lock()
		d.sent[id] = sentMark{since: e.A.StatusSince, at: now, item: it}
		d.mu.Unlock()
		if err := p.Queue.Typed(it.ID, p.now()); err != nil {
			// Typed in, but the file can't say so: if the deck stops before
			// its turn ends, the next start types it in again.
			log.Printf("queue %s: %s typed in, and keeping that failed: %v", id, it.ID, err)
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case err == nil:
		delete(d.retry, id)
		log.Printf("queue %s: delivered %s", id, it.ID)
		auditQueue(p, it, "deliver queued prompt", auditDone, "")
	case waitable(err):
		// It got busy in between: next time it is idle. Nothing changed:
		// its status change redraws the screens.
		if err := p.Queue.PutBack(it); err != nil {
			d.unsave(it, true, err)
		}
		return false
	default:
		if err := p.Queue.PutBack(it); err != nil {
			d.unsave(it, true, err)
		}
		d.retry[id] = now.Add(p.Timing.Retry)
		log.Printf("queue %s: %s not delivered: %v", id, it.ID, err)
		auditQueue(p, it, "deliver queued prompt", auditFailed, err.Error())
	}
	return true
}

// The status an audit line of the queue shows, as the web API would say it.
const (
	auditDone     = 204
	auditNotTaken = 409
	auditGone     = 410
	auditFailed   = 500
)

// auditQueue records what the queue did with a prompt, under who queued it.
func auditQueue(p Parts, it queuefile.Item, action string, code int, why string) {
	if p.Audit == nil {
		return
	}
	detail := it.ID + " to " + it.Agent
	if why != "" {
		detail += ": " + why
	}
	p.Audit.Log(devices.AuditEntry{Device: it.By, Action: action, Status: code, Detail: detail})
}
