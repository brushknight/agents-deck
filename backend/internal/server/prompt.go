package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// MaxPromptBytes is the longest prompt POST /v1/agents/{id}/prompt takes.
const MaxPromptBytes = prompt.MaxBytes

// promptBodyHelp is the answer to a prompt whose body doesn't read.
const promptBodyHelp = `body must be {"text": "...", "mode": "now"|"interrupt"|"queue"|"type"}`

// CleanPrompt checks a prompt's text before it is typed into a terminal
// (prompt.NewText).
func CleanPrompt(text string) (string, error) {
	t, err := prompt.NewText(text)
	return string(t), err
}

// promptAnswer is how POST /v1/agents/{id}/prompt answers a prompt that went
// in, and the detail of its audit line: queue mode says whether it was typed
// in now or kept, and where; the other modes answer 204 with no detail.
func promptAnswer(c agentprompt.AgentPromptCommand, sent queuesvc.Sent) (status int, note string) {
	switch {
	case c.Mode != prompt.Queue:
		return http.StatusNoContent, ""
	case sent.Now:
		return http.StatusOK, "sent now"
	}
	where := "back"
	if sent.Front {
		where = "front"
	}
	return http.StatusAccepted, "queued " + sent.ID + " at the " + where
}

// Prompt sends an agent a prompt for a caller that has no HTTP request (a
// Telegram chat; c.Caller is set): the same text check and command as POST
// /v1/agents/{id}/prompt, through the bus, the same wait for an agent
// another action holds as Deck Link's, and the same audit line and traffic.
// status is the line's status; a refusal's text is what the API answers.
func (s *Server) Prompt(ctx context.Context, c agentprompt.AgentPromptCommand) (sent queuesvc.Sent, status int, err error) {
	who, path := c.Caller.String(), "/v1/agents/"+c.AgentID+"/prompt"
	note := ""
	defer func() {
		s.logCall(who, http.MethodPost, path, status, note)
		if s.Devices != nil {
			s.Devices.Seen(c.Caller.Name) // as the API's in-process path always did
		}
	}()
	if c.Text, err = CleanPrompt(c.Text); err != nil {
		return sent, http.StatusBadRequest, err
	}
	// This line is written here: the bus leaves it to its caller, as it
	// does for the API's own requests.
	ctx = context.WithValue(bus.WithLockWait(ctx, dispatchWait), auditedKey{}, true)
	sent, err = bus.Send[agentprompt.AgentPromptCommand, queuesvc.Sent](ctx, s.commands(), c)
	if err != nil {
		status = statusOf(err)
		var refused *bus.RefusedError
		if errors.As(err, &refused) && !refused.LocalOnly { // the words of every refusal (auditRefused)
			note = "refused: " + string(refused.By.Scope) + ", needs " + string(refused.Need)
		}
		if err.Error() == "" {
			err = errors.New(http.StatusText(status))
		}
		return sent, status, err
	}
	status, note = promptAnswer(c, sent)
	return sent, status, nil
}
