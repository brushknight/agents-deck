package agent

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func TestFirstStatus(t *testing.T) {
	for tool, want := range map[string]model.Status{"shell": model.Idle, "claude": model.Starting, "codex": model.Starting, "sim": model.Starting} {
		if got := FirstStatus(tool); got != want {
			t.Errorf("%s starts %s, want %s", tool, got, want)
		}
	}
}
