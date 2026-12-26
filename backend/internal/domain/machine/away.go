package machine

// The away rule: what happens to a call for another machine's agent while
// that machine is out of reach (Grigorii, decision 4, 26 Dec 2026, and the
// brief's section 3).
//
// A call either waits in this machine's outbox and goes when the machine is
// back, or is refused at once (503) with words that say which machine is out
// of reach and since when. The line between them: a call that only makes
// sense now is refused, because by the time the machine is back the agent
// has moved on. An answer may land on a question that is gone, a "now"
// prompt on an agent that is busy again, an interrupt on a turn that ended
// long ago, a stop (dismiss) or a resume a day after you asked. Focus and
// handoff are not in the brief; they are refused too, since acting on them
// a day late would surprise. A queued prompt is meant for later anyway, so
// it waits.
//
// What still waits: queued prompts, a queue cancel, and the edits (rank,
// project, hat, move, attention, pet/hatch), as in 0.8.0. Rank and project
// stop going through the outbox once they are on the shared feed (P6).

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// WaitLimit is how long a call waits in the outbox for a machine out of
// reach. After that it is dropped, not sent: a prompt queued a day ago is
// more likely to surprise than to help.
const WaitLimit = 24 * time.Hour

// MayWait says whether a call for an agent (rest, as AgentCall reads it, and
// its body) may wait in the outbox while the agent's machine is out of
// reach. false: refuse it now (Refusal says why). A read never waits.
func MayWait(method, rest string, body []byte) bool {
	if method == "GET" {
		return false
	}
	switch rest {
	case "answer", "interrupt", "dismiss", "resume", "focus", "handoff":
		return false
	case "prompt":
		return promptMode(body) == prompt.Queue
	}
	return true
}

// promptMode is the mode a prompt's body asks for, as the API reads it: no
// mode is "now". A body that doesn't parse has no mode, so it doesn't wait
// (the other machine would refuse it anyway).
func promptMode(body []byte) prompt.SendMode {
	var b struct {
		Mode string `json:"mode"`
	}
	_ = json.Unmarshal(body, &b)
	return prompt.SendMode(b.Mode)
}

// Why says why a call that may not wait did not go.
type Why int

const (
	// Away: the machine is out of reach; the call never left.
	Away Why = iota
	// NoAnswer: the call went, but no answer came back in time, so it may
	// have run there.
	NoAnswer
	// NotKept: the machine answered that it can't keep which calls ran
	// right now, so it did not run the call.
	NotKept
)

// Refusal is the words for a call MayWait refused (rest, as AgentCall reads
// it), for why. since is when machine went out of reach (zero: not known
// yet), shown as a clock time on the day it happened, with the date before
// that; pass it in the reader's zone.
func Refusal(machine, rest string, why Why, since, now time.Time) string {
	what, next := "the call", "Try again once "+machine+" is back"
	switch rest {
	case "answer":
		// The question may be gone by the time the machine is back, so the
		// answer is not kept for later.
		what, next = "the answer", "Answer again once "+machine+" is back"
	case "interrupt":
		what = "the interrupt"
	case "dismiss":
		what = "the stop"
	case "prompt":
		what, next = "the prompt", "Queue it instead (mode queue): it waits up to 24 h and goes in when "+machine+" is back"
	}
	switch why {
	case NoAnswer:
		return fmt.Sprintf("%s did not answer in time, so %s may or may not have gone in. Check the agent before you try again", machine, what)
	case NotKept:
		return fmt.Sprintf("%s can't keep track of which calls ran right now, so %s was not run. Try again in a moment", machine, what)
	}
	return fmt.Sprintf("%s is out of reach%s, so %s was not sent. %s", machine, sinceWords(since, now), what, next)
}

// sinceWords is " since 14:02" when since is today, else
// " since 24 Dec 14:02"; "" when it isn't known.
func sinceWords(since, now time.Time) string {
	if since.IsZero() {
		return ""
	}
	if y, m, d := since.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return " since " + since.Format("15:04")
	}
	return " since " + since.Format("2 Jan 15:04")
}
