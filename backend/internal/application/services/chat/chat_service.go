// Package chat is the chat service: what a chat app's bridge (Telegram)
// asks of the deck. A chat's messages go to its agent as one prompt command
// from the caller "telegram" (chat.Caller(), scope act), through the bus, in
// queue mode: typed in at once to an idle agent, else kept until its turn
// ends. Who may talk to the deck at all is decided before, by the rules in
// domain/chat.
package chat

import (
	"context"
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/chat"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// Prompter sends a prompt command through the bus and writes its audit
// line and traffic as POST /v1/agents/{id}/prompt does. status is that
// line's status (an HTTP status code): 400 for a text the deck can't type.
// A refusal's text is never empty: it is what the web API answers.
type Prompter func(ctx context.Context, c agentprompt.AgentPromptCommand) (sent queuesvc.Sent, status int, err error)

// Service is the chat service.
type Service struct{ prompt Prompter }

// NewService is the chat service, sending its commands with p.
func NewService(p Prompter) *Service { return &Service{prompt: p} }

// Deliver gives agent a chat's prompt, from chat.Caller(), in queue mode. A
// refusal is one of chat's errors when the chat has words for it (the
// agent is gone, stopped, its queue is full, or nothing can type into it),
// else the deck's own words.
func (s *Service) Deliver(ctx context.Context, agent, text string) (chat.Delivery, error) {
	sent, status, err := s.prompt(ctx, agentprompt.AgentPromptCommand{AgentID: agent, Text: text, Mode: prompt.Queue, Caller: chat.Caller()})
	if err != nil {
		return chat.Delivery{}, Refusal(status, err.Error())
	}
	return chat.Delivery{Queued: sent.Queued, Position: sent.Position, ID: sent.ID}, nil
}

// The audit statuses refusal reads: no such agent, and a session nothing
// can type into.
const (
	statusNotFound      = 404
	statusUnprocessable = 422
)

// Refusal is the deck's answer to a prompt as the chat is told it, read
// from its audit status and its words as the web API gives them.
func Refusal(status int, msg string) error {
	switch {
	case status == statusNotFound:
		return chat.ErrAgentGone
	case msg == apperrors.ErrAgentExited.Error():
		return chat.ErrAgentStopped
	case msg == apperrors.ErrQueueFull.Error():
		return chat.ErrQueueFull
	case status == statusUnprocessable:
		return chat.ErrNoTyping
	}
	return errors.New(msg)
}
