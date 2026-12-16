package server

// The deck's prompt queue (services/queue), wired to the server's parts.

import (
	"context"
	"time"

	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Timings of delivery, variables so tests can shorten them.
var (
	// queueTick: how often the queue is looked at besides every change.
	queueTick = time.Second
	// queueTurnWait: how long a delivered prompt may take to start a turn
	// (queuesvc.Timing.TurnWait).
	queueTurnWait = time.Minute
	// queueRetry: after a prompt couldn't be typed in, when to try again.
	queueRetry = 30 * time.Second
	// queueGone: how long an agent can be off the deck before its queue is dropped.
	queueGone = 10 * time.Minute
)

// delivery is the queue's bookkeeping, kept by the server across calls.
type delivery struct{ queuesvc.Marks }

func (d *delivery) heldWhy(id string) string { return d.HeldWhy(id) }
func (d *delivery) inFlight(id string) bool  { return d.InFlight(id) }

// QueuedPrompt is one row of GET /v1/agents/{id}/queue.
type QueuedPrompt = httpapi.QueuedPrompt

// Holder says whether the computer is too busy for work that can wait, and
// why, in words for whoever asked (cpuguard.Guard).
type Holder interface {
	Holding() (bool, string)
}

// queueService is the prompt and queue service over the server's parts,
// read on every call.
func (s *Server) queueService() *queuesvc.Service {
	return queuesvc.New(&s.queue.Marks, s.queueParts)
}

func (s *Server) queueParts() queuesvc.Parts {
	p := queuesvc.Parts{Queue: s.Queue, Store: s.Store, Locks: s.Commands().Locks(), Now: time.Now,
		Timing: queuesvc.Timing{Tick: queueTick, TurnWait: queueTurnWait, Retry: queueRetry, Gone: queueGone}}
	p.Prompts, _ = s.Ctl.(Prompter)
	p.Typer, _ = s.Ctl.(Typer)
	if s.Guard != nil {
		p.Guard = s.Guard
	}
	if s.Audit != nil {
		p.Audit = s.Audit
	}
	return p
}

// RunQueue types queued prompts in as their agents become idle, until ctx
// ends. Start it once, with the service.
func (s *Server) RunQueue(ctx context.Context) { s.queueService().Run(ctx) }

// deliver is one pass of the queue at now.
func (s *Server) deliver(now time.Time) { s.queueService().Deliver(now) }

// holding: the CPU guard holds queued prompts now.
func (s *Server) holding() (bool, string) {
	if s.Guard == nil {
		return false, ""
	}
	return s.Guard.Holding()
}

// QueueHeldWhy is why agent id's queued prompts are held, "" when they
// aren't (MCP's Core).
func (s *Server) QueueHeldWhy(id string) string { return s.queue.heldWhy(id) }
