package agent

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Each event leads to its status from every status; an unknown event changes
// nothing.
func TestApply(t *testing.T) {
	all := []model.Status{model.Starting, model.Running, model.Waiting, model.Idle, model.Error, model.Exited, ""}
	for ev, want := range map[Event]model.Status{
		Launched: model.Starting,
		Working:  model.Running,
		Asked:    model.Waiting,
		Done:     model.Idle,
		Failed:   model.Error,
		Ended:    model.Exited,
	} {
		for _, from := range all {
			if got := Apply(from, ev); got != want {
				t.Errorf("%s from %q: %q, want %q", ev, from, got, want)
			}
		}
	}
	for _, from := range all {
		if got := Apply(from, Event(0)); got != from {
			t.Errorf("unknown event from %q: %q", from, got)
		}
	}
}

func TestEventNames(t *testing.T) {
	for ev, want := range map[Event]string{Launched: "launched", Working: "working", Asked: "asked", Done: "done", Failed: "failed", Ended: "ended", Event(99): "unknown"} {
		if ev.String() != want {
			t.Errorf("%d: %q, want %q", int(ev), ev, want)
		}
	}
}
