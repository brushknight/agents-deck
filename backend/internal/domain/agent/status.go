package agent

import "github.com/brushknight/agents-deck/backend/internal/domain/model"

// Event is something that happened to an agent, as a harness, a watcher or
// the deck itself saw it. The adapters say what happened (a hook, a line in
// a transcript, a screen); the status machine says what status follows.
type Event int

const (
	// Launched: the deck starts it, restarts it, resumes it or hands it to
	// another account.
	Launched Event = iota + 1
	// Working: a turn begins or goes on (a prompt, a tool, an answered
	// question, a subagent at work).
	Working
	// Asked: it waits on a question or a permission.
	Asked
	// Done: its turn is over (it finished, was stopped, or a permission was
	// declined), and it waits for a prompt.
	Done
	// Failed: its turn stopped on an error.
	Failed
	// Ended: its process or session is gone.
	Ended
)

// statusAfter is the status each event leads to.
var statusAfter = map[Event]model.Status{
	Launched: model.Starting,
	Working:  model.Running,
	Asked:    model.Waiting,
	Done:     model.Idle,
	Failed:   model.Error,
	Ended:    model.Exited,
}

// Apply is the status machine: the status an agent in from moves to on ev.
// Every event leads to its status from any status: the deck refuses no
// change, it names why one happens. An unknown event changes nothing.
func Apply(from model.Status, ev Event) model.Status {
	if to, ok := statusAfter[ev]; ok {
		return to
	}
	return from
}

func (ev Event) String() string {
	switch ev {
	case Launched:
		return "launched"
	case Working:
		return "working"
	case Asked:
		return "asked"
	case Done:
		return "done"
	case Failed:
		return "failed"
	case Ended:
		return "ended"
	}
	return "unknown"
}
