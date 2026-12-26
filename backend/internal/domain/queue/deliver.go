// Package queue holds the rule for queued prompts: when an agent's next
// queued prompt is typed in, and what became of the last one.
package queue

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Agent is what the delivery rule reads of an agent.
type Agent struct {
	OnDeck bool
	Status model.Status
	Since  time.Time // its statusSince
	// Trusted: the deck sees this agent start and end its turns (Claude, an
	// agent in an app), so a prompt that starts no turn wasn't taken.
	Trusted bool
}

// Marks are what the queue remembers about an agent between passes.
type Marks struct {
	Missing time.Time // off the deck since (zero: seen on the deck)
	// Sent: the last queued prompt typed in, until its turn ends.
	Sent   bool
	SentAt time.Time // when it was typed in
	// SentSince: the agent's statusSince when it was typed in.
	SentSince time.Time
	// Held: the queue holds until the agent's status moves.
	Held bool
	// HeldSince: the agent's statusSince when it was held (zero: held at the
	// start, before the agent was seen).
	HeldSince time.Time
	Retry     time.Time // typing failed: not before then
}

// Timing is how long the rule waits.
type Timing struct {
	TurnWait time.Duration // for a delivered prompt to start a turn
	Gone     time.Duration // off the deck before its queue is dropped
}

// Step is what to do with the agent's queue now.
type Step int

const (
	// Wait: nothing now.
	Wait Step = iota
	// Drop: the agent left the deck for good; its queue goes.
	Drop
	// NotTaken: the last prompt started no turn; it goes back to the front
	// of the queue, which holds from the agent's statusSince.
	NotTaken
	// Deliver: type in the next queued prompt.
	Deliver
)

// Decision is the rule's answer. Besides the step, it says which marks
// change.
type Decision struct {
	Step Step
	// NoteMissing: the agent just went missing; remember now.
	NoteMissing bool
	// Taken: the last prompt typed in was taken (its turn ran, or the deck
	// can't see turns); it leaves the file.
	Taken bool
	// AdoptHold: a hold from the start now has the agent's statusSince.
	AdoptHold bool
	// Lift: the hold lifts (the agent's status moved).
	Lift bool
}

// Decide is the delivery rule. Only an idle agent takes the next prompt:
// running finishes its turn, waiting needs your answer first, starting gets
// ready. One at a time: after a prompt is typed in, the next waits until its
// turn has run. A prompt that starts no turn in an agent whose turns the
// deck sees wasn't taken: it comes back and the queue holds until the
// agent's status moves, never on a timer, so nothing more is typed into the
// state that ate it.
func Decide(a Agent, m Marks, now time.Time, t Timing) Decision {
	var d Decision
	if !a.OnDeck {
		if m.Missing.IsZero() {
			d.NoteMissing = true
			m.Missing = now
		}
		if now.Sub(m.Missing) >= t.Gone {
			d.Step = Drop
		}
		return d
	}
	if a.Status != model.Idle {
		return d
	}
	if m.Sent {
		if a.Since.Equal(m.SentSince) { // no turn seen since it was typed in
			if now.Sub(m.SentAt) < t.TurnWait {
				return d // the last one hasn't started its turn yet
			}
			if a.Trusted {
				d.Step = NotTaken
				return d
			}
		}
		// Its turn ended (idle since a later time), or a tool the deck can't
		// see: it was taken.
		d.Taken = true
	}
	if m.Held {
		if m.HeldSince.IsZero() {
			d.AdoptHold = true
			return d
		}
		if a.Since.Equal(m.HeldSince) {
			return d // still in the state that ate the last one
		}
		d.Lift = true
	}
	if now.Before(m.Retry) {
		return d
	}
	d.Step = Deliver
	return d
}

// Trusts says whether the deck sees this agent start and end its turns
// (Claude through its hooks, an agent in an app through the app). Other
// tools show "running" or "idle" without knowing.
func Trusts(a model.Agent) bool { return a.Tool == "claude" || a.App != "" }
