package machine

import (
	"testing"
	"time"
)

// Only a queued prompt and the calls that are not about the agent's turn
// wait; an answer, a prompt for now (or interrupt, or type) and an
// interrupt don't, and nor does a read.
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
		{"POST", "dismiss", ``, true},
		{"POST", "focus", ``, true},
		{"POST", "queue/qza1ynl/cancel", ``, true},
	} {
		if got := MayWait(c.method, c.rest, []byte(c.body)); got != c.want {
			t.Errorf("%s %s %s: %v, want %v", c.method, c.rest, c.body, got, c.want)
		}
	}
}

func TestRefusal(t *testing.T) {
	now := time.Date(2026, 12, 26, 15, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		rest     string
		since    time.Time
		noAnswer bool
		want     string
	}{
		{"answer", now.Add(-58 * time.Minute), false, "attic is out of reach since 14:02, so the answer was not sent. Answer again once attic is back"},
		{"interrupt", now.Add(-58 * time.Minute), false, "attic is out of reach since 14:02, so the interrupt was not sent. Try again once attic is back"},
		{"prompt", now.Add(-58 * time.Minute), false, "attic is out of reach since 14:02, so the prompt was not sent. Queue it instead (mode queue): it waits up to 24 h and goes in when attic is back"},
		{"prompt", time.Date(2026, 12, 24, 9, 5, 0, 0, time.UTC), false, "attic is out of reach since 24 Dec 09:05, so the prompt was not sent. Queue it instead (mode queue): it waits up to 24 h and goes in when attic is back"},
		{"interrupt", time.Time{}, false, "attic is out of reach, so the interrupt was not sent. Try again once attic is back"},
		{"answer", time.Time{}, true, "attic did not answer in time, so the answer may or may not have gone in. Check the agent before you try again"},
	} {
		if got := Refusal("attic", c.rest, c.since, now, c.noAnswer); got != c.want {
			t.Errorf("%s since %v:\n got: %s\nwant: %s", c.rest, c.since, got, c.want)
		}
	}
}
