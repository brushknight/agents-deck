package machine

import (
	"testing"
	"time"
)

// Only a queued prompt, a queue cancel and the edits wait; an answer, a
// prompt for now (or interrupt, or type), an interrupt, a stop, a resume,
// a focus and a handoff don't, and nor does a read.
func TestMayWait(t *testing.T) {
	for _, c := range []struct {
		method, rest, body string
		want               bool
	}{
		{"POST", "prompt", `{"text":"later","mode":"queue"}`, true},
		{"POST", "prompt", `{"text":"now"}`, false}, // no mode is now
		{"POST", "prompt", `{"text":"now","mode":"now"}`, false},
		{"POST", "prompt", `{"text":"stop","mode":"interrupt"}`, false},
		{"POST", "prompt", `{"text":"ahead","mode":"type"}`, false},
		{"POST", "prompt", `not json`, false},
		{"POST", "answer", `{"promptId":"p1","key":"1"}`, false},
		{"POST", "interrupt", ``, false},
		{"GET", "queue", ``, false},
		{"PUT", "rank", `{"rank":40}`, true},
		{"PUT", "project", `{"project":"docs"}`, true},
		{"POST", "dismiss", ``, false}, // stop
		{"POST", "resume", ``, false},
		{"POST", "focus", ``, false},
		{"POST", "handoff", `{"account":"work"}`, false},
		{"POST", "move", `{"slot":3}`, true},
		{"POST", "hat", `{"shape":"cap"}`, true},
		{"POST", "queue/qza1ynl/cancel", ``, true},
	} {
		if got := MayWait(c.method, c.rest, []byte(c.body)); got != c.want {
			t.Errorf("%s %s %s: %v, want %v", c.method, c.rest, c.body, got, c.want)
		}
	}
}

func TestRefusal(t *testing.T) {
	now := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	today := now.Add(-58 * time.Minute)
	for _, c := range []struct {
		rest  string
		why   Why
		since time.Time
		want  string
	}{
		{"answer", Away, today, "attic is out of reach since 14:02, so the answer was not sent. Answer again once attic is back"},
		{"interrupt", Away, today, "attic is out of reach since 14:02, so the interrupt was not sent. Try again once attic is back"},
		{"dismiss", Away, today, "attic is out of reach since 14:02, so the stop was not sent. Try again once attic is back"},
		{"resume", Away, today, "attic is out of reach since 14:02, so the call was not sent. Try again once attic is back"},
		{"prompt", Away, today, "attic is out of reach since 14:02, so the prompt was not sent. Queue it instead (mode queue): it waits up to 24 h and goes in when attic is back"},
		{"prompt", Away, time.Date(2026, 12, 24, 9, 5, 0, 0, time.UTC), "attic is out of reach since 24 Dec 09:05, so the prompt was not sent. Queue it instead (mode queue): it waits up to 24 h and goes in when attic is back"},
		{"interrupt", Away, time.Time{}, "attic is out of reach, so the interrupt was not sent. Try again once attic is back"},
		{"answer", NoAnswer, time.Time{}, "attic did not answer in time, so the answer may or may not have gone in. Check the agent before you try again"},
		{"answer", NotKept, time.Time{}, "attic can't keep track of which calls ran right now, so the answer was not run. Try again in a moment"},
	} {
		if got := Refusal("attic", c.rest, c.why, c.since, now); got != c.want {
			t.Errorf("%s (%d) since %v:\n got: %s\nwant: %s", c.rest, c.why, c.since, got, c.want)
		}
	}
}
