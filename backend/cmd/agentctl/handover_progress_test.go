package main

import (
	"testing"
	"time"
)

// A move says each step once. While the archive arrives it says how much
// and how fast, at most every 10 seconds, or when another whole tenth
// arrived; never on every ask.
func TestProgressLines(t *testing.T) {
	const total = 400 << 20
	steps := []struct {
		p    moveProgress
		took time.Duration // since the last line printed
		want string
	}{
		{moveProgress{From: "attic", Step: "asking"}, 3 * time.Second, ""},
		{moveProgress{From: "attic", Step: "packing"}, 3 * time.Second, "  packing the conversation on attic"},
		{moveProgress{From: "attic", Step: "packing"}, 3 * time.Second, ""},
		{moveProgress{From: "attic", Step: "sending", Sent: 0, Total: total}, 3 * time.Second, "  received 0 bytes of 400 MB (0%)"},
		// 3 s later, 9%: no line yet.
		{moveProgress{From: "attic", Step: "sending", Sent: 36 << 20, Total: total}, 3 * time.Second, ""},
		// 10 s since the last line: one, with the speed since it.
		{moveProgress{From: "attic", Step: "sending", Sent: 36 << 20, Total: total}, 10 * time.Second, "  received 36 MB of 400 MB (9%), 3.6 MB/s"},
		// 3 s later, past 10%: one, at once.
		{moveProgress{From: "attic", Step: "sending", Sent: 48 << 20, Total: total}, 3 * time.Second, "  received 48 MB of 400 MB (12%), 4.0 MB/s"},
		// Still within the same tenth, 3 s later: none.
		{moveProgress{From: "attic", Step: "sending", Sent: 60 << 20, Total: total}, 3 * time.Second, ""},
		{moveProgress{From: "attic", Step: "unpacking", Sent: total, Total: total}, 3 * time.Second, "  received all 400 MB; unpacking and checking it here"},
		{moveProgress{From: "attic", Step: "unpacking", Sent: total, Total: total}, 3 * time.Second, ""},
		{moveProgress{From: "attic", Step: "starting"}, 3 * time.Second, "  putting its folder on its branch and starting Claude here"},
	}
	var said moveProgress
	for i, s := range steps {
		got := progressLine(said, s.p, s.took)
		if got != s.want {
			t.Errorf("step %d: %q, want %q", i, got, s.want)
		}
		if got != "" {
			said = s.p
		}
	}
}
