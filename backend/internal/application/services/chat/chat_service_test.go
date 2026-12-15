package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// A chat's prompt is the prompt command in queue mode, at the back, from
// the caller "telegram" holding act on the network, with its text as the
// bridge built it; how the deck took it comes back as is.
func TestDeliverSendsTheCommand(t *testing.T) {
	var got []agentprompt.AgentPromptCommand
	s := NewService(func(_ context.Context, c agentprompt.AgentPromptCommand) (queuesvc.Sent, int, error) {
		got = append(got, c)
		return queuesvc.Sent{Queued: true, Position: 2, ID: "q1a2b3c"}, 202, nil
	})
	d, err := s.Deliver(context.Background(), "m4x8z1", "[Telegram] Robin Vale:\n\nfix it")
	if err != nil || d != (chat.Delivery{Queued: true, Position: 2, ID: "q1a2b3c"}) {
		t.Fatalf("%+v %v", d, err)
	}
	want := agentprompt.AgentPromptCommand{AgentID: "m4x8z1", Text: "[Telegram] Robin Vale:\n\nfix it", Mode: prompt.Queue,
		Caller: access.Caller{Kind: access.KindDevice, Name: "telegram"}.Holding(access.Act, access.Network)}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("sent %+v", got)
	}
	if got[0].By().String() != "telegram" || got[0].Need() != access.Act || !got[0].By().Scope.Allows(got[0].Need()) {
		t.Errorf("caller %v holds %q, needs %q", got[0].By(), got[0].By().Scope, got[0].Need())
	}
}

// The deck's refusals, as the chat is told them: the four it has words for,
// anything else in the deck's own words.
func TestRefusal(t *testing.T) {
	odd := errors.New("tmux: no such session")
	for _, c := range []struct {
		status int
		msg    string
		want   error
		text   string
	}{
		{404, apperrors.ErrAgentNotFound.Error(), chat.ErrAgentGone, ""},
		{404, "", chat.ErrAgentGone, ""},
		{409, apperrors.ErrAgentExited.Error(), chat.ErrAgentStopped, ""},
		{409, apperrors.ErrQueueFull.Error(), chat.ErrQueueFull, ""},
		{422, apperrors.ErrReadOnly.Error() + ": this session runs in another terminal", chat.ErrNoTyping, ""},
		{409, "the agent is busy: another action holds it", nil, "the agent is busy: another action holds it"},
		{400, "the prompt is empty", nil, "the prompt is empty"},
		{500, odd.Error(), nil, odd.Error()},
	} {
		got := Refusal(c.status, c.msg)
		switch {
		case c.want != nil && !errors.Is(got, c.want):
			t.Errorf("%d %q: %v, want %v", c.status, c.msg, got, c.want)
		case c.want == nil && (got.Error() != c.text || errors.Is(got, chat.ErrAgentGone)):
			t.Errorf("%d %q: %v", c.status, c.msg, got)
		}
	}
	s := NewService(func(context.Context, agentprompt.AgentPromptCommand) (queuesvc.Sent, int, error) {
		return queuesvc.Sent{Queued: true}, 409, apperrors.ErrQueueFull
	})
	if d, err := s.Deliver(context.Background(), "m4x8z1", "x"); !errors.Is(err, chat.ErrQueueFull) || d != (chat.Delivery{}) {
		t.Errorf("%+v %v", d, err)
	}
}
