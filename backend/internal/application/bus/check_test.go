package bus

import (
	"context"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Check refuses as Send would and writes nothing: the transport that asks
// words the refusal's line. A caller it lets through is checked again by
// Send, which writes the command's one line.
func TestCheck(t *testing.T) {
	b, audit, traffic := newBus(t)
	ran := 0
	Register(b, func(_ context.Context, c pokeCommand) (string, error) { ran++; return "", nil })
	looker := board.Holding(access.View, access.Network)
	err := Check(pokeCommand{AgentID: "a1", Caller: looker})
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.Need != access.Act || !errors.Is(err, apperrors.ErrForbidden) ||
		err.Error() != "desk-panel may view, this needs act" {
		t.Fatalf("view: %v", err)
	}
	away := board.Holding(access.Admin, access.Network)
	if err := Check(pokeCommand{AgentID: "a1", Caller: away, surface: access.Local}); !errors.Is(err, apperrors.ErrLocalOnly) {
		t.Errorf("from the network: %v", err)
	}
	doer := board.Holding(access.Act, access.Network)
	if err := Check(pokeCommand{AgentID: "a1", Caller: doer}); err != nil {
		t.Fatalf("act: %v", err)
	}
	if got := audit.all(); len(got) != 0 || ran != 0 || len(traffic.all()) != 0 {
		t.Errorf("a check wrote %q, ran %d, traffic %q", got, ran, traffic.all())
	}
	if _, err := Send[pokeCommand, string](context.Background(), b, pokeCommand{AgentID: "a1", Caller: doer}); err != nil || ran != 1 {
		t.Fatalf("send after check: %v, ran %d", err, ran)
	}
	if got := audit.all(); len(got) != 1 {
		t.Errorf("send wrote %q, want one line", got)
	}
}
