package agent

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentfocus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentresume"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func newBus(ctl *fakeController) *bus.Bus {
	b := bus.New(nil, nil, nil)
	Register(b, NewService(ctl))
	return b
}

// Each command reaches the controller with what it carries.
func TestService_Commands(t *testing.T) {
	ctl := &fakeController{}
	b := newBus(ctl)
	ctx := context.Background()
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	for _, err := range []error{
		send(ctx, b, agentanswer.AgentAnswerCommand{AgentID: "a1", PromptID: "q7", Key: "2", Caller: by}),
		send(ctx, b, agentinterrupt.AgentInterruptCommand{AgentID: "a1", Caller: by}),
		send(ctx, b, agentfocus.AgentFocusCommand{AgentID: "a1", Caller: by}),
		send(ctx, b, agentdismiss.AgentDismissCommand{AgentID: "a1", Caller: by}),
		send(ctx, b, agentresume.AgentResumeCommand{AgentID: "a1", Caller: by}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"answer a1 q7 2", "interrupt a1", "focus a1", "dismiss a1", "resume a1"}
	if !reflect.DeepEqual(ctl.calls, want) {
		t.Errorf("%q", ctl.calls)
	}
}

func send[M bus.Message](ctx context.Context, b *bus.Bus, m M) error {
	_, err := bus.Send[M, Done](ctx, b, m)
	return err
}

// The controller's error comes back as it is, for the transport's table.
func TestService_Errors(t *testing.T) {
	ctl := &fakeController{err: apperrors.ErrStalePrompt}
	b := newBus(ctl)
	by := access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)
	err := send(context.Background(), b, agentanswer.AgentAnswerCommand{AgentID: "a1", Caller: by})
	if !errors.Is(err, apperrors.ErrStalePrompt) {
		t.Errorf("%v", err)
	}
}

// What each command needs: act to work with an agent, admin to take it off
// the deck or start it again. A board with act can't dismiss.
func TestService_Scopes(t *testing.T) {
	ctl := &fakeController{}
	b := newBus(ctl)
	need := map[string]access.Scope{}
	for _, m := range b.Messages() {
		need[m.Name()] = m.Need()
		if m.Surface() != access.Network {
			t.Errorf("%s works on this computer only", m.Name())
		}
	}
	want := map[string]access.Scope{
		"POST /v1/agents/{id}/answer":    access.Act,
		"POST /v1/agents/{id}/interrupt": access.Act,
		"POST /v1/agents/{id}/focus":     access.Act,
		"POST /v1/agents/{id}/dismiss":   access.Admin,
		"POST /v1/agents/{id}/resume":    access.Admin,
	}
	if !reflect.DeepEqual(need, want) {
		t.Errorf("%v", need)
	}
	board := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Act, access.Network)
	if err := send(context.Background(), b, agentdismiss.AgentDismissCommand{AgentID: "a1", Caller: board}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("dismiss with act: %v", err)
	}
	if len(ctl.calls) != 0 {
		t.Errorf("ran %q", ctl.calls)
	}
}
