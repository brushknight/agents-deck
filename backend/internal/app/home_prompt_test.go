package app

import (
	"context"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// An agent started from Home gets its first prompt through the server's
// command bus, the one every other prompt goes in on (checked, audited,
// queued). Without that wiring every Home start logs "first prompt not
// sent" and the prompt is lost.
func TestHomeStartPromptsThroughTheCommandBus(t *testing.T) {
	w := wireDeck(t, false)
	w.cfg.LinkPorts = func() []boardlink.PortConfig { return nil }
	w.wireLink()
	wireAdmin(w.admin.Admin, w.web.Server, w.link.Hub, w.link.Ports, w.link.WifiDefault, false, false) // as wireAdminRoutes does
	if w.admin.Admin.Starter == nil {
		t.Fatal("the management API can't start agents")
	}
	if w.admin.Admin.Prompts == nil {
		t.Fatal("the management API has no bus for the first prompt")
	}
	b := w.admin.Admin.Prompts()
	if b != w.web.Server.Commands() {
		t.Fatal("the first prompt goes in on another bus than the server's commands")
	}
	by := access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)
	for _, m := range []prompt.SendMode{prompt.Now, prompt.Queue} {
		_, err := bus.Send[agentprompt.AgentPromptCommand, queuesvc.Sent](context.Background(), b,
			agentprompt.AgentPromptCommand{AgentID: "n0b0dy", Text: "made-up first prompt", Mode: m, Caller: by})
		if !errors.Is(err, apperrors.ErrAgentNotFound) {
			t.Errorf("%s: a prompt for no agent: %v, want not found (the handler ran)", m, err)
		}
	}
}
