package claude

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
)

// The Stop hook with its transcript read ahead (outside the store's lock)
// ends the turn exactly as Apply, which reads it under the lock: the reply
// is the last answer, the agent is idle. A read that no longer fits (the
// tick read the transcript meanwhile) is taken again.
func TestStopReadAheadAsApply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	t0 := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	lines := []string{
		prompt(t0, "fix the login bug"),
		reply(t0.Add(time.Second), "m1", "", text("Fixed: the token check ran too early.")),
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := ev("Stop")
	stop.TranscriptPath = path
	start := func() *sessions.Entry {
		e := &sessions.Entry{Transcript: path}
		Apply(e, ev("UserPromptSubmit", "prompt", "fix the login bug"))
		return e
	}

	want := start()
	Apply(want, stop)
	if want.A.LastAnswer == "" {
		t.Fatal("the fixture gives no answer")
	}
	for name, moveOn := range map[string]bool{"read ahead": false, "read ahead, then the tick read": true} {
		got := start()
		r := ReadForHook(*got, stop)
		if moveOn {
			tailOf(got)
		}
		ApplyRead(got, stop, r)
		if got.A.Status != want.A.Status || got.A.LastAnswer != want.A.LastAnswer || got.Offset != want.Offset ||
			!reflect.DeepEqual(got.A.Subagents, want.A.Subagents) {
			t.Errorf("%s: %s %q at %d, want %s %q at %d", name, got.A.Status, got.A.LastAnswer, got.Offset,
				want.A.Status, want.A.LastAnswer, want.Offset)
		}
	}
	if r := ReadForHook(*start(), ev("PreToolUse")); r.ok {
		t.Error("only Stop reads ahead")
	}
}
