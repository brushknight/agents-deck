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

// Another hook moves the agent on between the read ahead and the lock: a
// new transcript (the session was cleared), or a new run of Claude Code
// (subagents launched before it are over). The read no longer fits, and
// the Stop ends as Apply ends it.
func TestStopReadAheadMovedOn(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	old := Now
	Now = func() time.Time { return t0.Add(2 * time.Second) }
	t.Cleanup(func() { Now = old })
	write := func(name string, lines ...string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := write("first.jsonl", prompt(t0, "fix the login bug"),
		launch(t0.Add(500*time.Millisecond), "a1b2c3d4", "find the tests"),
		reply(t0.Add(time.Second), "m1", "", text("Fixed in the first session.")))
	second := write("second.jsonl", prompt(t0, "fix the login bug"),
		reply(t0.Add(time.Second), "m2", "", text("Fixed in the second session.")))
	cleared := ev("UserPromptSubmit", "prompt", "fix the login bug")
	cleared.TranscriptPath = second

	for _, c := range []struct {
		name    string
		between Event
		check   func(e *sessions.Entry) bool // the case really moved the agent on
	}{
		{"a new transcript", cleared, func(e *sessions.Entry) bool { return e.A.LastAnswer == "Fixed in the second session." }},
		{"a new run", ev("SessionStart"), func(e *sessions.Entry) bool { return len(e.A.Subagents) == 0 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := func(ahead bool) *sessions.Entry {
				e := &sessions.Entry{Transcript: first}
				Apply(e, ev("UserPromptSubmit", "prompt", "fix the login bug"))
				stop := ev("Stop") // no path of its own: the agent's transcript
				var r HookRead
				if ahead {
					r = ReadForHook(*e, stop)
				}
				Apply(e, c.between)
				if ahead {
					ApplyRead(e, stop, r)
				} else {
					Apply(e, stop)
				}
				return e
			}
			want, got := run(false), run(true)
			if !c.check(want) {
				t.Fatalf("the fixture doesn't move on: %s %q, subagents %v", want.A.Status, want.A.LastAnswer, want.A.Subagents)
			}
			if got.A.Status != want.A.Status || got.A.LastAnswer != want.A.LastAnswer || got.Transcript != want.Transcript ||
				got.Offset != want.Offset || !reflect.DeepEqual(got.A.Subagents, want.A.Subagents) {
				t.Errorf("read ahead: %s %q %s at %d, subagents %v; want %s %q %s at %d, subagents %v",
					got.A.Status, got.A.LastAnswer, filepath.Base(got.Transcript), got.Offset, got.A.Subagents,
					want.A.Status, want.A.LastAnswer, filepath.Base(want.Transcript), want.Offset, want.A.Subagents)
			}
		})
	}
}

// A Stop that names a new transcript starts the tail over: the tokens and
// cost come from the new file only, though the old one left usage and a
// partial line behind, and the new file's first line counts.
func TestStopNewTranscriptStartsOver(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.jsonl")
	partial := `{"type":"assistant","message":{"id":"m9","model":"claude-opus-5-5","usage":{"input_tokens":`
	if err := os.WriteFile(oldPath, []byte(usageLine+partial), 0o600); err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(dir, "new.jsonl")
	first := `{"type":"assistant","message":{"id":"n1","model":"claude-opus-5-5","usage":{"input_tokens":3,"output_tokens":40,"cache_read_input_tokens":200,"cache_creation_input_tokens":70}}}` + "\n"
	if err := os.WriteFile(newPath, []byte(first), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := &sessions.Entry{Transcript: newPath}
	tailOf(fresh)
	if fresh.A.Tokens.Input != 3 || fresh.A.Tokens.Output != 40 || fresh.A.CostUSD == 0 {
		t.Fatalf("the fixture: %+v $%v", fresh.A.Tokens, fresh.A.CostUSD)
	}
	stop := ev("Stop")
	stop.TranscriptPath = newPath
	for name, ahead := range map[string]bool{"Apply": false, "read ahead": true} {
		t.Run(name, func(t *testing.T) {
			e := &sessions.Entry{Transcript: oldPath}
			tailOf(e)
			if e.Pending != partial || len(e.Usage) != 1 {
				t.Fatalf("the old transcript leaves %q and %d usage", e.Pending, len(e.Usage))
			}
			if ahead {
				ApplyRead(e, stop, ReadForHook(*e, stop))
			} else {
				Apply(e, stop)
			}
			if e.A.Tokens != fresh.A.Tokens || e.A.CostUSD != fresh.A.CostUSD || e.Offset != int64(len(first)) || e.Pending != "" {
				t.Errorf("%+v $%v at %d, pending %q; want %+v $%v at %d", e.A.Tokens, e.A.CostUSD, e.Offset, e.Pending,
					fresh.A.Tokens, fresh.A.CostUSD, len(first))
			}
		})
	}
}
