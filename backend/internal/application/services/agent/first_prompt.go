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

// SendFirst sends a new agent its first prompt; every start with one goes
// through here (MCP start_agent, a project start from Home). It waits for
// the agent to get ready, then types the prompt in. When the agent asks
// something first (trusting its folder), or isn't ready in time, the prompt
// goes in its queue instead and waits there until the question is answered
// and the agent is idle. It is never dropped: the error says why nothing was
// sent (the agent quit or is gone, or the send failed).
func SendFirst(w Waiter, id string, send FirstSend) (FirstPrompt, error) {
	var out FirstPrompt
	switch err := w.WaitReady(id, FirstWait); {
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
	q, err := send(prompt.Queue)
	if err != nil {
		return out, err
	}
	out.Queued, out.Prompted = q, q == ""
	return out, nil
}
