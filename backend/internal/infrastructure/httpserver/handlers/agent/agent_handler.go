// Package agent holds the API's calls for an agent
// (/v1/agents/{id}/<call>), but for its queue (handlers/queue): each reads
// the body into its command, sends it on the bus and gives the answer.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentattention"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentfocus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandoff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentproject"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrank"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentresume"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/pethatch"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Calls are the calls for an agent, by route.
var Calls = map[string]httpapi.Call{
	"POST /v1/agents/{id}/answer": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		var in struct {
			PromptID string `json:"promptId"`
			Key      string `json:"key"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&in); err != nil {
			return httpapi.BadBody(apperrors.BadJSON)
		}
		return httpapi.SendFor(ctx, b, agentanswer.AgentAnswerCommand{AgentID: id, PromptID: in.PromptID, Key: in.Key, Caller: by})
	},
	"POST /v1/agents/{id}/prompt": promptCall,
	"POST /v1/agents/{id}/focus": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, _ io.Reader) httpapi.Answer {
		return httpapi.SendFor(ctx, b, agentfocus.AgentFocusCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/interrupt": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, _ io.Reader) httpapi.Answer {
		return httpapi.SendFor(ctx, b, agentinterrupt.AgentInterruptCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/dismiss": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, _ io.Reader) httpapi.Answer {
		return httpapi.SendFor(ctx, b, agentdismiss.AgentDismissCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/move": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		var in struct {
			Slot *int `json:"slot"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&in); err != nil || in.Slot == nil ||
			*in.Slot < 0 || *in.Slot > store.MaxSlot {
			return httpapi.BadBody(apperrors.MoveBodyHelp)
		}
		return httpapi.SendFor(ctx, b, agentmove.AgentMoveCommand{AgentID: id, Slot: *in.Slot, Caller: by})
	},
	"POST /v1/agents/{id}/attention": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		var in struct {
			Slot *int `json:"slot"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&in); err != nil || in.Slot == nil ||
			*in.Slot < 1 || *in.Slot > store.AttentionSpots {
			return httpapi.BadBody(apperrors.AttentionBodyHelp)
		}
		return httpapi.SendFor(ctx, b, agentattention.AgentAttentionCommand{AgentID: id, Spot: *in.Slot, Caller: by})
	},
	"POST /v1/agents/{id}/hat": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		var in httpapi.HatBody
		if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&in); err != nil {
			return httpapi.BadBody(apperrors.AgentHatBodyHelp)
		}
		return httpapi.SendFor(ctx, b, hatset.AgentHatSetCommand{AgentID: id, Shape: in.Shape, Color: in.Color, Auto: in.Auto, Caller: by})
	},
	"POST /v1/agents/{id}/resume": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, _ io.Reader) httpapi.Answer {
		return httpapi.SendFor(ctx, b, agentresume.AgentResumeCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/pet/hatch": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, _ io.Reader) httpapi.Answer {
		return httpapi.SendFor(ctx, b, pethatch.PetHatchCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/handoff": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		var in struct {
			Account string `json:"account"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&in); err != nil || in.Account == "" {
			return httpapi.BadBody(apperrors.HandoffBodyHelp)
		}
		newID, err := bus.Send[agenthandoff.AgentHandoffCommand, string](ctx, b,
			agenthandoff.AgentHandoffCommand{AgentID: id, Account: in.Account, Caller: by})
		if err != nil {
			return httpapi.Acted(err)
		}
		return httpapi.Answer{Code: http.StatusOK, Body: map[string]string{"id": newID}}
	},
	// A rank and a project are the agent map's (the link service): admin.
	"PUT /v1/agents/{id}/rank": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		n, err := httpapi.ReadRank(body)
		if err != nil {
			return httpapi.BadBody(err.Error())
		}
		return httpapi.SendFor(ctx, b, agentrank.AgentRankCommand{AgentID: id, Rank: n, Caller: by})
	},
	"PUT /v1/agents/{id}/project": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
		var in struct {
			Project *string `json:"project"`
		}
		raw, _ := io.ReadAll(io.LimitReader(body, 1024))
		if err := json.Unmarshal(raw, &in); err != nil || !bytes.Contains(raw, []byte(`"project"`)) {
			return httpapi.BadBody(apperrors.ProjectBodyHelp)
		}
		return httpapi.SendFor(ctx, b, agentproject.AgentProjectCommand{AgentID: id, Project: in.Project, Caller: by})
	},
}

// promptCall is POST /v1/agents/{id}/prompt: the mode (now by default,
// interrupt with "interrupt": true), the queue position and the text are
// checked before the command goes. Queue mode answers whether the prompt
// was typed in now (200) or kept (202, its id and place); the others 204.
func promptCall(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
	var in struct {
		Text      string `json:"text"`
		Interrupt bool   `json:"interrupt"`
		Mode      string `json:"mode"`     // now | interrupt | queue | type ("": now, or interrupt with "interrupt": true)
		Position  string `json:"position"` // queue only: back (default) | front
	}
	if err := json.NewDecoder(io.LimitReader(body, 3*prompt.MaxBytes)).Decode(&in); err != nil {
		return httpapi.BadBody(apperrors.PromptBodyHelp)
	}
	mode := prompt.SendMode(in.Mode)
	switch {
	case mode == "" && in.Interrupt:
		mode = prompt.Interrupt
	case mode == "":
		mode = prompt.Now
	case !mode.Valid():
		return httpapi.BadBody(apperrors.ModeHelp)
	case in.Interrupt && mode != prompt.Interrupt:
		return httpapi.BadBody(apperrors.InterruptModeHelp)
	}
	if in.Position != "" && in.Position != "back" && in.Position != "front" {
		return httpapi.BadBody(`"position" is back or front`)
	}
	text, err := httpapi.CleanPrompt(in.Text)
	if err != nil {
		return httpapi.BadBody(err.Error())
	}
	c := agentprompt.AgentPromptCommand{AgentID: id, Text: text, Mode: mode, Front: in.Position == "front", Caller: by}
	sent, err := bus.Send[agentprompt.AgentPromptCommand, queuesvc.Sent](ctx, b, c)
	if err != nil || mode != prompt.Queue {
		return httpapi.Acted(err)
	}
	code, note := httpapi.PromptAnswer(c, sent)
	if sent.Now {
		return httpapi.Answer{Code: code, Body: map[string]any{"status": "sent"}, Note: note}
	}
	return httpapi.Answer{Code: code, Body: map[string]any{"status": "queued", "id": sent.ID, "position": sent.Position}, Note: note}
}
