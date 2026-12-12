package server

// Queued prompts: POST /v1/agents/{id}/prompt with "mode": "queue" keeps a
// prompt for a busy agent and types it in once the agent's turn ends (its
// status goes idle). One at a time: after each, the next waits until the
// turn that prompt started has ended too. An agent waiting on a question or
// permission holds its queue (nothing is ever answered for you); it goes on
// once the question is answered and the turn ends. Every prompt goes in
// through the Prompter, the same path as "now".

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/redact"
)

// Timings of delivery, variables so tests can shorten them.
var (
	// queueTick: how often the queue is looked at besides every change.
	queueTick = time.Second
	// queueTurnWait: how long a delivered prompt may take to start a turn
	// (the agent leaves idle). For an agent whose status the deck trusts
	// (Claude, an agent in an app), a prompt that starts no turn by then
	// wasn't taken: it goes back to the queue, which holds (see held). For
	// other tools, whose status the deck can't see, the next one goes then.
	queueTurnWait = time.Minute
	// queueRetry: after a prompt couldn't be typed in, when to try again.
	queueRetry = 30 * time.Second
	// queueGone: how long an agent can be off the deck before its queue is dropped.
	queueGone = 10 * time.Minute
)

// delivery is the queue's bookkeeping, per agent.
type delivery struct {
	mu       sync.Mutex
	restored bool                   // the sent marks kept in the queue file are read back
	typing   map[string]*sync.Mutex // one prompt typed into an agent at a time
	sent     map[string]sentMark    // the last queued prompt typed in, until its turn ends
	held     map[string]heldMark    // agents whose last delivered prompt started no turn
	retry    map[string]time.Time   // typing failed: not before then
	missing  map[string]time.Time   // off the deck since
}

type sentMark struct {
	since time.Time // the agent's statusSince when it was typed in (idle since then)
	at    time.Time
	item  queue.Item // what was typed: back to the queue if it starts no turn
}

// heldMark: an agent's queue holds because the last prompt typed into it
// started no turn (it may have gone to a question or a picker the deck
// read as idle). It holds until the agent's status moves (a turn ran, or
// the question was answered), never on a timer: typing more into the same
// state would lose those too.
type heldMark struct {
	since time.Time // the agent's statusSince when it was held
	why   string
}

// heldWhy: the queue of agent id holds, and why ("" when it doesn't).
const heldNotTaken = "the last queued prompt typed in started no turn (it may have gone to a question or a picker); the queue goes on once the agent's status changes"

func (d *delivery) heldWhy(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	return d.held[id].why
}

func (d *delivery) init() {
	if d.typing == nil {
		d.typing, d.sent = map[string]*sync.Mutex{}, map[string]sentMark{}
		d.retry, d.missing = map[string]time.Time{}, map[string]time.Time{}
		d.held = map[string]heldMark{}
	}
}

// restore reads back, once, the prompts the queue file says were being typed
// in when the service stopped: each is looked at again as if just typed in
// (deliverOne), so it is either taken (a turn ran since) or comes back.
func (d *delivery) restore(q *queue.Queue) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	if d.restored || q == nil {
		return
	}
	d.restored = true
	for _, it := range q.Sent() {
		if _, ok := d.sent[it.Agent]; ok {
			continue
		}
		m := sentMark{at: *it.Sent, item: it}
		if it.SentSince != nil {
			m.since = *it.SentSince
		}
		d.sent[it.Agent] = m
	}
}

// lock serialises typing into one agent (the queue and a direct prompt
// would otherwise interleave their keys).
func (d *delivery) lock(id string) func() {
	d.mu.Lock()
	d.init()
	m := d.typing[id]
	if m == nil {
		m = &sync.Mutex{}
		d.typing[id] = m
	}
	d.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// inFlight: a queued prompt was typed in and its turn hasn't ended yet, or
// the queue holds: a new prompt waits in the queue rather than being typed
// into the same state.
func (d *delivery) inFlight(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	_, sent := d.sent[id]
	_, held := d.held[id]
	return sent || held
}

// trustsStatus: the deck sees this agent start and end its turns (Claude
// through its hooks, an agent in an app through the app). Other tools show
// "running" or "idle" without knowing.
func trustsStatus(a model.Agent) bool { return a.Tool == "claude" || a.App != "" }

// prompt types text into the agent through the Prompter, one at a time per agent.
func (s *Server) prompt(p Prompter, id, text string, interrupt bool) error {
	defer s.queue.lock(id)()
	return p.Prompt(id, text, interrupt)
}

// waitable: the agent is busy in a way that ends by itself (or with your answer).
func waitable(err error) bool {
	return errors.Is(err, ErrBusy) || errors.Is(err, ErrAsking) || errors.Is(err, ErrStarting)
}

// QueuedPrompt is one row of GET /v1/agents/{id}/queue.
type QueuedPrompt struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	By       string    `json:"by"`
	QueuedAt time.Time `json:"queuedAt"`
}

// enqueue answers a prompt sent with "mode": "queue": typed in now when the
// agent is idle and nothing waits before it, else kept.
func (s *Server) enqueue(w http.ResponseWriter, r *http.Request, p Prompter, id, text string, front bool) {
	if s.Queue == nil {
		writeErr(w, http.StatusNotImplemented, "queueing prompts is not available here")
		return
	}
	// While the CPU guard holds, an MCP client's prompt waits in the queue
	// even for an idle agent; what a person sends goes in at once.
	held, _ := s.holding()
	mcpHeld := held && callerIs(r).Kind == access.KindToken
	s.queue.restore(s.Queue)
	if s.Queue.Count(id) == 0 && !s.queue.inFlight(id) && !mcpHeld {
		err := s.prompt(p, id, text, false)
		if err == nil {
			auditNote(r, "sent now")
			writeJSON(w, http.StatusOK, map[string]any{"status": "sent"})
			return
		}
		if !waitable(err) {
			s.act(w, err)
			return
		}
	} else {
		e, ok := s.Store.Get(id)
		switch {
		case !ok:
			s.act(w, ErrNotFound)
			return
		case e.A.Status == model.Exited:
			s.act(w, ErrExited)
			return
		}
	}
	it, pos, err := s.Queue.Add(id, text, callerOf(r), front)
	if errors.Is(err, queue.ErrFull) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	where := "back"
	if front {
		where = "front"
	}
	auditNote(r, "queued "+it.ID+" at the "+where)
	log.Printf("queue %s: %s queued %s (%d bytes, %s)", id, callerOf(r), it.ID, len(text), where)
	s.Store.Touch()
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued", "id": it.ID, "position": pos})
}

func (s *Server) getQueue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	out := []QueuedPrompt{}
	if s.Queue != nil {
		for _, it := range s.Queue.List(id) {
			out = append(out, QueuedPrompt{ID: it.ID, Text: redact.String(it.Text), // listed redacted; delivered as typed
				By: it.By, QueuedAt: it.Queued})
		}
	}
	if _, ok := s.Store.Get(id); !ok && len(out) == 0 {
		writeErr(w, http.StatusNotFound, ErrNotFound.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"queue": out})
}

func (s *Server) cancelQueued(w http.ResponseWriter, r *http.Request) {
	if s.Queue == nil {
		writeErr(w, http.StatusNotFound, "no such queued prompt")
		return
	}
	id, qid := r.PathValue("id"), r.PathValue("qid")
	_, ok, err := s.Queue.Cancel(id, qid)
	switch {
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	case !ok:
		writeErr(w, http.StatusNotFound, "no such queued prompt: it was sent or cancelled already")
	default:
		auditNote(r, "cancelled "+qid)
		log.Printf("queue %s: %s cancelled %s", id, callerOf(r), qid)
		s.Store.Touch()
		w.WriteHeader(http.StatusNoContent)
	}
}

// RunQueue types queued prompts in as their agents become idle, until ctx
// ends. Start it once, with the service.
func (s *Server) RunQueue(ctx context.Context) {
	if s.Queue == nil || s.Store == nil {
		return
	}
	ch, unsub := s.Store.Subscribe()
	defer unsub()
	tick := time.NewTicker(queueTick)
	defer tick.Stop()
	for {
		s.deliver(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ch:
		case <-tick.C:
		}
	}
}

// Holder says whether the computer is too busy for work that can wait, and
// why, in words for whoever asked (cpuguard.Guard).
type Holder interface {
	Holding() (bool, string)
}

// holding: the CPU guard holds queued prompts now.
func (s *Server) holding() (bool, string) {
	if s.Guard == nil {
		return false, ""
	}
	return s.Guard.Holding()
}

// deliver types in the next queued prompt of every agent that is ready for
// it, unless the CPU guard holds them (the computer is busy). A prompt sent
// to an idle agent with an empty queue still goes in at once (enqueue).
func (s *Server) deliver(now time.Time) {
	s.queue.restore(s.Queue)
	waiting := s.Queue.Agents()
	// An agent with a delivered prompt that hasn't started its turn is looked
	// at too, even with nothing left in its queue: a prompt that starts no
	// turn must come back, not be forgotten because it was the last one.
	s.queue.mu.Lock()
	s.queue.init()
	for id := range s.queue.sent {
		if _, ok := waiting[id]; !ok {
			waiting[id] = 0
		}
	}
	// "Off the deck since" only counts while something waits for the agent:
	// an old mark would drop the queue of an agent that came back and left
	// again at once, instead of 10 minutes after it left.
	for id := range s.queue.missing {
		if _, ok := waiting[id]; !ok {
			delete(s.queue.missing, id)
		}
	}
	s.queue.mu.Unlock()
	if len(waiting) == 0 {
		return
	}
	if held, _ := s.holding(); held {
		return
	}
	p, ok := s.Ctl.(Prompter)
	if !ok {
		return
	}
	for id := range waiting {
		if s.deliverOne(p, id, now) {
			s.Store.Touch()
		}
	}
}

// deliverOne types in agent id's next prompt if it is ready; it reports
// whether the queue changed.
func (s *Server) deliverOne(p Prompter, id string, now time.Time) bool {
	d := &s.queue
	e, ok := s.Store.Get(id)
	d.mu.Lock()
	d.init()
	if !ok {
		if d.missing[id].IsZero() {
			d.missing[id] = now
		}
		gone := now.Sub(d.missing[id]) >= queueGone
		if !gone {
			d.mu.Unlock()
			return false
		}
		// Forget the agent, so the next pass doesn't look at it again: a
		// delivered prompt kept in sent would bring it back every pass.
		_, wasSent := d.sent[id]
		delete(d.sent, id)
		delete(d.held, id)
		delete(d.retry, id)
		delete(d.missing, id)
		d.mu.Unlock()
		dropped, err := s.Queue.Drop(id)
		if err != nil {
			log.Printf("queue %s: dropping the queue of an agent that left: %v", id, err)
		}
		for _, it := range dropped {
			s.auditQueue(it, "drop queued prompt", http.StatusGone, "the agent left the deck")
		}
		return wasSent || len(dropped) > 0
	}
	delete(d.missing, id)
	// Only an idle agent takes the next one: running finishes its turn,
	// waiting needs your answer first, starting gets ready.
	if e.A.Status != model.Idle {
		d.mu.Unlock()
		return false
	}
	if m, ok := d.sent[id]; ok {
		if e.A.StatusSince.Equal(m.since) { // no turn seen since it was typed in
			if now.Sub(m.at) < queueTurnWait {
				d.mu.Unlock()
				return false // the last one hasn't started its turn yet
			}
			if trustsStatus(e.A) {
				// It started no turn: it wasn't taken (a question or picker the
				// deck read as idle ate it). Back to the front of the queue,
				// which holds; typing the next one into the same state would
				// lose it too.
				delete(d.sent, id)
				d.held[id] = heldMark{since: e.A.StatusSince, why: heldNotTaken}
				d.mu.Unlock()
				s.putBack(m.item)
				log.Printf("queue %s: %s started no turn: back in the queue, which holds until the agent's status changes", id, m.item.ID)
				s.auditQueue(m.item, "queued prompt not taken", http.StatusConflict, "it started no turn; the queue holds")
				return true
			}
		}
		// Its turn ended (idle since a later time), or a tool the deck can't
		// see: it was taken, and leaves the file.
		delete(d.sent, id)
		if err := s.Queue.Done(m.item.ID); err != nil {
			log.Printf("queue %s: %s was taken, and keeping that failed: %v", id, m.item.ID, err)
		}
	}
	if h, ok := d.held[id]; ok {
		if e.A.StatusSince.Equal(h.since) {
			d.mu.Unlock()
			return false // still in the state that ate the last one
		}
		delete(d.held, id) // its status moved: a turn ran, or the question was answered
		log.Printf("queue %s: no longer held", id)
	}
	if now.Before(d.retry[id]) {
		d.mu.Unlock()
		return false
	}
	d.mu.Unlock()

	it, ok := s.Queue.Next(id)
	if !ok {
		return false
	}
	// Marked as sent in the file before a key is typed: a crash from here on
	// leaves it there, and the next start looks at it again (restore).
	ok, err := s.Queue.Send(it.ID, e.A.StatusSince, now)
	if err != nil {
		d.mu.Lock()
		d.retry[id] = now.Add(queueRetry)
		d.mu.Unlock()
		log.Printf("queue %s: %s not delivered: keeping it as sent failed: %v", id, it.ID, err)
		return false
	}
	if !ok {
		return false // cancelled in between
	}
	err = s.prompt(p, id, it.Text, false)
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case err == nil:
		d.sent[id] = sentMark{since: e.A.StatusSince, at: now, item: it}
		delete(d.retry, id)
		log.Printf("queue %s: delivered %s", id, it.ID)
		s.auditQueue(it, "deliver queued prompt", http.StatusNoContent, "")
	case waitable(err):
		s.putBack(it) // it got busy in between: next time it is idle
		return false  // nothing changed: its status change redraws the screens
	default:
		s.putBack(it)
		d.retry[id] = now.Add(queueRetry)
		log.Printf("queue %s: %s not delivered: %v", id, it.ID, err)
		s.auditQueue(it, "deliver queued prompt", http.StatusInternalServerError, err.Error())
	}
	return true
}

// putBack returns it to the front of its agent's queue. A failed save is
// logged: the prompt then stays in the file marked as sent, and the next
// start puts it back (restore).
func (s *Server) putBack(it queue.Item) {
	if err := s.Queue.PutBack(it); err != nil {
		log.Printf("queue %s: putting %s back failed: %v", it.Agent, it.ID, err)
	}
}

// auditQueue records what the queue did with a prompt, under who queued it.
func (s *Server) auditQueue(it queue.Item, action string, code int, why string) {
	if s.Audit == nil {
		return
	}
	detail := it.ID + " to " + it.Agent
	if why != "" {
		detail += ": " + why
	}
	s.Audit.Log(devices.AuditEntry{Device: it.By, Action: action, Status: code, Detail: detail})
}

// ---- audit notes -----------------------------------------------------------------

type noteKey struct{}

// withNote gives the request a place for a handler's audit detail.
func withNote(r *http.Request) (*http.Request, *string) {
	note := new(string)
	return r.WithContext(context.WithValue(r.Context(), noteKey{}, note)), note
}

// auditNote adds a detail to the request's audit line (the queued prompt's id…).
func auditNote(r *http.Request, s string) {
	if p, ok := r.Context().Value(noteKey{}).(*string); ok {
		*p = s
	}
}
