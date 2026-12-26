package machine

// The away rule: what happens to a call for another machine's agent while
// that machine is out of reach (Grigorii, decision 4, 26 Dec 2026).
//
// A call either waits in this machine's outbox and goes when the machine is
// back, or is refused at once (503) with words that say which machine is out
// of reach and since when. The line between them: a call that only makes
// sense now is refused, because by the time the machine is back the agent
// has moved on. An answer may land on a question that is gone, a "now"
// prompt on an agent that is busy again, an interrupt on a turn that ended
// long ago. A queued prompt is meant for later anyway, so it waits.
//
// Every other call (rank, project, focus, dismiss, a queue cancel, ...)
// waits as it did in 0.8.0. The shared fields (rank, project) stop going
// through the outbox once they are on the shared feed (P6).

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
	case "answer", "interrupt":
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

// Refusal is the words for a call MayWait refused, while machine is out of
// reach since since (zero: not known yet). noAnswer: the link looked up and
// the call went, but no answer came back in time, so it may have gone in
// there, and the words say to check before trying again. since is shown as
// a clock time on the day it happened, with the date before that; pass it
// in the reader's zone.
func Refusal(machine, rest string, since, now time.Time, noAnswer bool) string {
	what, next := "the call", "Try again once "+machine+" is back"
	switch rest {
	case "answer":
		// The question may be gone by the time the machine is back, so the
		// answer is not kept for later.
		what, next = "the answer", "Answer again once "+machine+" is back"
	case "interrupt":
		what = "the interrupt"
	case "prompt":
		what, next = "the prompt", "Queue it instead (mode queue): it waits up to 24 h and goes in when "+machine+" is back"
	}
	if noAnswer {
		return fmt.Sprintf("%s did not answer in time, so %s may or may not have gone in. Check the agent before you try again", machine, what)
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
