package agent

import (
	"errors"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// FirstWait is how long a new agent has to get ready for its first prompt.
var FirstWait = 60 * time.Second

// Waiter waits for an agent the deck just started (controller.Starter).
type Waiter interface {
	WaitReady(id string, timeout time.Duration) error
}

// FirstSend sends a new agent's first prompt in mode, as POST
// /v1/agents/{id}/prompt does ("now", or "queue": typed in now when the
// agent can take it, else kept in its queue). It returns the queue id when
// the prompt was kept.
type FirstSend func(mode prompt.SendMode) (queued string, err error)

// FirstPrompt is what became of a new agent's first prompt.
type FirstPrompt struct {
	// Prompted: typed in.
	Prompted bool
	// Queued is the queue id the prompt waits under, typed in once the
	// agent is idle: it asked something first, or wasn't ready in time.
	Queued string
	// Asking: the agent asks something before it can work (trusting its
	// folder); it waits for your answer.
	Asking bool
	// Late: the agent wasn't ready in FirstWait.
	Late bool
}

// Note says what became of the prompt, for an answer or the log.
func (f FirstPrompt) Note() string {
	switch {
	case f.Prompted:
		return "the first prompt is typed in"
	case f.Asking:
		return "it asks something before it can work: answer it; the first prompt is queued (" + f.Queued + ") and goes in once the agent is idle"
	case f.Late:
		return "it wasn't ready in " + FirstWait.String() + ": the first prompt is queued (" + f.Queued + ") and goes in once the agent is idle"
	}
	return "the first prompt is queued (" + f.Queued + ") and goes in once the agent is idle"
}

// FirstQueue keeps a new agent's first prompt in its queue file while the
// agent gets ready, so a deck restart in that time doesn't lose it: the
// queue types it in once the agent is idle. Zero, the deck has no queue
// file and the prompt waits in memory, as before.
type FirstQueue struct {
	// Keep puts the prompt in the agent's queue without typing it in, even
	// when the agent could take it now. It returns the queue id.
	Keep func() (queued string, err error)
	// TakeBack takes the kept prompt out of the queue to type it in at once.
	// False: it is no longer waiting there (the queue is typing it in or
	// has, or you cancelled it), so it must not be typed in again.
	TakeBack func(queued string) (bool, error)
}

// SendFirst sends a new agent its first prompt; every start with one goes
// through here (MCP start_agent, a project start from Home). The prompt is
// kept in the agent's queue file at once (q), then it waits for the agent to
// get ready, takes the prompt back and types it in. When the agent asks
// something first (trusting its folder), the prompt stays in its queue and
// waits there until the question is answered and the agent is idle; so it
// does after a deck restart. Not ready in time, it is sent in queue mode,
// as before. It is never dropped: the error says why nothing was sent (the
// agent quit or is gone, or the send failed).
func SendFirst(w Waiter, id string, send FirstSend, q FirstQueue) (FirstPrompt, error) {
	var out FirstPrompt
	kept := ""
	if q.Keep != nil {
		k, err := q.Keep()
		switch {
		case errors.Is(err, apperrors.ErrAgentExited), errors.Is(err, apperrors.ErrAgentNotFound):
			return out, err
		case err == nil && k == "":
			// Typed in already (a queue that types in what an idle agent
			// can take): sending it again would send it twice.
			out.Prompted = true
			return out, nil
		case err == nil:
			kept = k
		}
		// Not kept (the deck has no queue): it waits in memory, as before.
	}
	ready := w.WaitReady(id, FirstWait)
	if kept != "" {
		switch {
		case errors.Is(ready, apperrors.ErrAgentAsking):
			// It stays in the queue until the question is answered.
			out.Asking, out.Queued = true, kept
			return out, nil
		case errors.Is(ready, apperrors.ErrAgentExited), errors.Is(ready, apperrors.ErrAgentNotFound):
			q.TakeBack(kept) // nothing will take it; the error says why
			return out, ready
		}
		// Ready, or not in time: taken back, then sent as before (typed in
		// now; late, in queue mode, which types it in now where it can).
		back, err := q.TakeBack(kept)
		switch {
		case err != nil:
			// Still in the queue, which types it in once the agent is idle.
			out.Queued, out.Late = kept, ready != nil
			return out, nil
		case !back:
			// The queue has it already: typing it in again would send it twice.
			out.Prompted = true
			return out, nil
		}
	}
	switch err := ready; {
	case err == nil:
		_, err := send(prompt.Now)
		if err == nil {
			out.Prompted = true
			return out, nil
		}
		if !errors.Is(err, apperrors.ErrAgentAsking) && !errors.Is(err, apperrors.ErrAgentStarting) && !errors.Is(err, apperrors.ErrAgentBusy) {
			return out, err
		}
		// It started asking or working in between: queue it.
		out.Asking = errors.Is(err, apperrors.ErrAgentAsking)
	case errors.Is(err, apperrors.ErrAgentAsking):
		out.Asking = true
	case errors.Is(err, apperrors.ErrAgentExited), errors.Is(err, apperrors.ErrAgentNotFound):
		return out, err
	default:
		out.Late = true
	}
	qid, err := send(prompt.Queue)
	if err != nil {
		return out, err
	}
	out.Queued, out.Prompted = qid, qid == ""
	return out, nil
}
