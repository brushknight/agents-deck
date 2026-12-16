package decklink

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// The prompt answer is the web API's, status and audit detail, for every
// mode and every way a prompt can go in: the two never part.
func TestPromptAnswerIsTheAPIOne(t *testing.T) {
	for _, mode := range []prompt.SendMode{prompt.Now, prompt.Interrupt, prompt.Queue, prompt.Type, ""} {
		for _, sent := range []queuesvc.Sent{
			{}, {Now: true}, {Queued: true, ID: "q1"}, {Queued: true, ID: "q2", Front: true, Position: 1},
			{Now: true, Front: true, ID: "q3"},
		} {
			c := agentprompt.AgentPromptCommand{Mode: mode}
			code, note := promptAnswer(c, sent)
			wantCode, wantNote := httpapi.PromptAnswer(c, sent)
			if code != wantCode || note != wantNote {
				t.Errorf("mode %q, %+v: %d %q, the API answers %d %q", mode, sent, code, note, wantCode, wantNote)
			}
		}
	}
}
