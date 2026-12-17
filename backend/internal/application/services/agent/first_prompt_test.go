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
		})
		if got != c.want || strings.Join(modes, " ") != c.modes || !errors.Is(err, c.err) || (c.err == nil && err != nil) {
			t.Errorf("%s: %+v sent %v err=%v; want %+v sent %q err=%v", c.name, got, modes, err, c.want, c.modes, c.err)
		}
	}
	// A queue that fails says so.
	if _, err := SendFirst(waitFor{apperrors.ErrAgentAsking}, "n3w0n3", func(prompt.SendMode) (string, error) { return "", apperrors.ErrNoQueue }); !errors.Is(err, apperrors.ErrNoQueue) {
		t.Errorf("failed send: %v", err)
	}
	// The note says where the prompt is.
	if n := (FirstPrompt{Queued: "q7ab2c", Asking: true}).Note(); !strings.Contains(n, "answer it") || !strings.Contains(n, "q7ab2c") {
		t.Errorf("note: %s", n)
	}
}
