package main

import (
	"testing"
	"time"
)

// A move says each step once, and while sending, how much arrived and
// how fast, every time it is asked.
func TestProgressLines(t *testing.T) {
	steps := []struct {
		p    moveProgress
		want string
	}{
		{moveProgress{From: "attic", Step: "asking"}, ""},
		{moveProgress{From: "attic", Step: "packing"}, "  packing the conversation on attic"},
		{moveProgress{From: "attic", Step: "packing"}, ""},
		{moveProgress{From: "attic", Step: "sending", Sent: 0, Total: 384 << 20}, "  received 0 bytes of 384 MB (0%)"},
		{moveProgress{From: "attic", Step: "sending", Sent: 36 << 20, Total: 384 << 20}, "  received 36 MB of 384 MB (9%), 12.0 MB/s"},
		{moveProgress{From: "attic", Step: "unpacking", Sent: 384 << 20, Total: 384 << 20}, "  received all 384 MB; unpacking and checking it here"},
		{moveProgress{From: "attic", Step: "unpacking", Sent: 384 << 20, Total: 384 << 20}, ""},
		{moveProgress{From: "attic", Step: "starting"}, "  putting its folder on its branch and starting Claude here"},
	}
	var prev moveProgress
	for i, s := range steps {
		if got := progressLine(prev, s.p, 3*time.Second); got != s.want {
			t.Errorf("step %d: %q, want %q", i, got, s.want)
		}
		prev = s.p
	}
}
