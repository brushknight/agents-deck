package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// waitFor is a new agent that gets ready, or not, as err says.
type waitFor struct{ err error }

func (w waitFor) WaitReady(string, time.Duration) error { return w.err }

// A first prompt is never dropped: typed in when the agent is ready, kept
// in its queue while it asks something first (trusting its folder) or isn't
// ready in time, and only an agent that quit or is gone gets nothing, with
// the error saying so.
func TestSendFirst(t *testing.T) {
	for _, c := range []struct {
		name   string
		ready  error
		now    error  // what typing it in now answers
		queued string // what the queue answers ("": typed in now)
		want   FirstPrompt
		modes  string // the modes it was sent in
		err    error
	}{
		{name: "ready", want: FirstPrompt{Prompted: true}, modes: "now"},
		{name: "asks to trust its folder", ready: apperrors.ErrAgentAsking, queued: "q7ab2c",
			want: FirstPrompt{Queued: "q7ab2c", Asking: true}, modes: "queue"},
		{name: "asks just after it was ready", now: apperrors.ErrAgentAsking, queued: "q7ab2c",
			want: FirstPrompt{Queued: "q7ab2c", Asking: true}, modes: "now queue"},
		{name: "busy just after it was ready", now: apperrors.ErrAgentBusy, queued: "q7ab2e",
			want: FirstPrompt{Queued: "q7ab2e"}, modes: "now queue"},
		{name: "starting just after it was ready", now: apperrors.ErrAgentStarting, queued: "q7ab2f",
			want: FirstPrompt{Queued: "q7ab2f"}, modes: "now queue"},
		{name: "answered before it was queued", ready: apperrors.ErrAgentAsking, want: FirstPrompt{Prompted: true, Asking: true}, modes: "queue"},
		{name: "not ready in time", ready: errors.New("not ready after 1m0s"), queued: "q7ab2d",
			want: FirstPrompt{Queued: "q7ab2d", Late: true}, modes: "queue"},
		{name: "quit", ready: apperrors.ErrAgentExited, err: apperrors.ErrAgentExited},
		{name: "gone", ready: apperrors.ErrAgentNotFound, err: apperrors.ErrAgentNotFound},
		{name: "refused", now: apperrors.ErrNoPrompts, modes: "now", err: apperrors.ErrNoPrompts},
	} {
		var modes []string
		got, err := SendFirst(waitFor{c.ready}, "n3w0n3", func(m prompt.SendMode) (string, error) {
			modes = append(modes, string(m))
			if m == prompt.Now {
				return "", c.now
			}
			return c.queued, nil
		}, FirstQueue{})
		if got != c.want || strings.Join(modes, " ") != c.modes || !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: %+v sent %v err=%v; want %+v sent %q err=%v", c.name, got, modes, err, c.want, c.modes, c.err)
		}
	}
	// A queue that fails says so.
	if _, err := SendFirst(waitFor{apperrors.ErrAgentAsking}, "n3w0n3", func(prompt.SendMode) (string, error) { return "", apperrors.ErrNoQueue }, FirstQueue{}); !errors.Is(err, apperrors.ErrNoQueue) {
		t.Errorf("failed send: %v", err)
	}
	// The note says where the prompt is.
	if n := (FirstPrompt{Queued: "q7ab2c", Asking: true}).Note(); !strings.Contains(n, "answer it") || !strings.Contains(n, "q7ab2c") {
		t.Errorf("note: %s", n)
	}
}

// A first prompt is in the agent's queue file from the moment the agent
// starts, so a deck restart while it gets ready doesn't lose it. Typed in at
// once, it is taken back first; if the queue has it already, it isn't typed
// in again.
func TestSendFirstKeepsItInTheQueue(t *testing.T) {
	for _, c := range []struct {
		name  string
		ready error
		keep  string // the queue id Keep gives ("": typed in already)
		kerr  error  // what Keep answers
		back  bool   // TakeBack found it still waiting
		berr  error
		want  FirstPrompt
		steps string
		err   error
	}{
		{name: "ready", keep: "q1", back: true, want: FirstPrompt{Prompted: true}, steps: "keep wait back:q1 now"},
		{name: "the queue typed it in first", keep: "q1", want: FirstPrompt{Prompted: true}, steps: "keep wait back:q1"},
		{name: "take back fails", keep: "q1", berr: errors.New("disk full"), want: FirstPrompt{Queued: "q1"}, steps: "keep wait back:q1"},
		{name: "asks to trust its folder", ready: apperrors.ErrAgentAsking, keep: "q1",
			want: FirstPrompt{Queued: "q1", Asking: true}, steps: "keep wait"},
		{name: "not ready in time", ready: errors.New("not ready after 1m0s"), keep: "q1", back: true,
			want: FirstPrompt{Queued: "q2", Late: true}, steps: "keep wait back:q1 queue"},
		{name: "not ready in time, the queue has it", ready: errors.New("not ready after 1m0s"), keep: "q1",
			want: FirstPrompt{Prompted: true}, steps: "keep wait back:q1"},
		{name: "quit while starting", ready: apperrors.ErrAgentExited, keep: "q1", back: true,
			steps: "keep wait back:q1", err: apperrors.ErrAgentExited},
		{name: "typed in by keep", keep: "", want: FirstPrompt{Prompted: true}, steps: "keep"},
		{name: "gone before keep", kerr: apperrors.ErrAgentNotFound, steps: "keep", err: apperrors.ErrAgentNotFound},
		{name: "no queue here", kerr: apperrors.ErrNoQueue, want: FirstPrompt{Prompted: true}, steps: "keep wait now"},
		{name: "ready, then asks", keep: "q1", back: true, want: FirstPrompt{Queued: "q2", Asking: true},
			steps: "keep wait back:q1 now queue"},
	} {
		var steps []string
		w := waitFunc(func() error { steps = append(steps, "wait"); return c.ready })
		send := func(m prompt.SendMode) (string, error) {
			steps = append(steps, string(m))
			if m == prompt.Now && c.name == "ready, then asks" {
				return "", apperrors.ErrAgentAsking
			}
			if m == prompt.Queue {
				return "q2", nil
			}
			return "", nil
		}
		q := FirstQueue{
			Keep: func() (string, error) { steps = append(steps, "keep"); return c.keep, c.kerr },
			TakeBack: func(id string) (bool, error) {
				steps = append(steps, "back:"+id)
				return c.back, c.berr
			},
		}
		got, err := SendFirst(w, "n3w0n3", send, q)
		if got != c.want || strings.Join(steps, " ") != c.steps || !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: %+v steps %v err=%v; want %+v steps %q err=%v", c.name, got, steps, err, c.want, c.steps, c.err)
		}
	}
}

// waitFunc is a new agent whose WaitReady answers what f does.
type waitFunc func() error

func (f waitFunc) WaitReady(string, time.Duration) error { return f() }
