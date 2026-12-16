package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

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
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// The API's calls for an agent (/v1/agents/{id}/<call>, the calls the
// forward rule in domain/machine lets go between machines), each read and
// answered in one place: its route on the listeners and a call another
// machine sent (runFromMachine) both run it, so a body reads, a command
// goes on the bus and the answer comes back alike, whoever sent it.

// agentHandler reads the call's body into its command or query, for by and
// the agent id (qid: a queue cancel's queued prompt), sends it on the bus
// and gives the answer.
type agentHandler func(ctx context.Context, s *Server, by access.Caller, id, qid string, body io.Reader) callAnswer

// callAnswer is what a call answers: the HTTP status, the JSON body (nil:
// none) and the detail of its audit line.
type callAnswer struct {
	code int
	body any
	note string
}

// badBody is the answer to a body the route can't take.
func badBody(words string) callAnswer {
	return callAnswer{code: http.StatusBadRequest, body: map[string]string{"error": words}}
}

// acted is the answer to a command that ran (204) or failed.
func acted(err error) callAnswer {
	if err == nil {
		return callAnswer{code: http.StatusNoContent}
	}
	return callAnswer{code: statusOf(err), body: map[string]string{"error": err.Error()}}
}

// sendFor sends m on the bus and answers as acted.
func sendFor[M bus.Message](ctx context.Context, s *Server, m M) callAnswer {
	_, err := bus.Send[M, agentsvc.Done](ctx, s.commands(), m)
	return acted(err)
}

// agentHandlers are the API's calls for an agent, by route: the bus's name
// for the command or query each sends.
var agentHandlers = map[string]agentHandler{
	"POST /v1/agents/{id}/answer": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		var b struct {
			PromptID string `json:"promptId"`
			Key      string `json:"key"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&b); err != nil {
			return badBody(badJSON)
		}
		return sendFor(ctx, s, agentanswer.AgentAnswerCommand{AgentID: id, PromptID: b.PromptID, Key: b.Key, Caller: by})
	},
	"POST /v1/agents/{id}/prompt": promptCall,
	"GET /v1/agents/{id}/queue": func(ctx context.Context, s *Server, by access.Caller, id, _ string, _ io.Reader) callAnswer {
		l, err := bus.Ask[queuelist.QueueListQuery, []queuesvc.Queued](ctx, s.commands(), queuelist.QueueListQuery{AgentID: id, Caller: by})
		if err != nil {
			return acted(err)
		}
		return callAnswer{code: http.StatusOK, body: queueBody(l)}
	},
	"POST /v1/agents/{id}/queue/{qid}/cancel": func(ctx context.Context, s *Server, by access.Caller, id, qid string, _ io.Reader) callAnswer {
		_, err := bus.Send[queuecancel.QueueCancelCommand, struct{}](ctx, s.commands(),
			queuecancel.QueueCancelCommand{AgentID: id, QueueID: qid, Caller: by})
		a := acted(err)
		if err == nil {
			a.note = "cancelled " + qid
		}
		return a
	},
	"POST /v1/agents/{id}/focus": func(ctx context.Context, s *Server, by access.Caller, id, _ string, _ io.Reader) callAnswer {
		return sendFor(ctx, s, agentfocus.AgentFocusCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/interrupt": func(ctx context.Context, s *Server, by access.Caller, id, _ string, _ io.Reader) callAnswer {
		return sendFor(ctx, s, agentinterrupt.AgentInterruptCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/dismiss": func(ctx context.Context, s *Server, by access.Caller, id, _ string, _ io.Reader) callAnswer {
		return sendFor(ctx, s, agentdismiss.AgentDismissCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/move": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		var b struct {
			Slot *int `json:"slot"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&b); err != nil || b.Slot == nil ||
			*b.Slot < 0 || *b.Slot > store.MaxSlot {
			return badBody(moveBodyHelp)
		}
		return sendFor(ctx, s, agentmove.AgentMoveCommand{AgentID: id, Slot: *b.Slot, Caller: by})
	},
	"POST /v1/agents/{id}/attention": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		var b struct {
			Slot *int `json:"slot"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&b); err != nil || b.Slot == nil ||
			*b.Slot < 1 || *b.Slot > store.AttentionSpots {
			return badBody(attentionBodyHelp)
		}
		return sendFor(ctx, s, agentattention.AgentAttentionCommand{AgentID: id, Spot: *b.Slot, Caller: by})
	},
	"POST /v1/agents/{id}/hat": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		var b hatBody
		if err := json.NewDecoder(io.LimitReader(body, 4096)).Decode(&b); err != nil {
			return badBody(agentHatBodyHelp)
		}
		return sendFor(ctx, s, hatset.AgentHatSetCommand{AgentID: id, Shape: b.Shape, Color: b.Color, Auto: b.Auto, Caller: by})
	},
	"POST /v1/agents/{id}/resume": func(ctx context.Context, s *Server, by access.Caller, id, _ string, _ io.Reader) callAnswer {
		return sendFor(ctx, s, agentresume.AgentResumeCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/pet/hatch": func(ctx context.Context, s *Server, by access.Caller, id, _ string, _ io.Reader) callAnswer {
		return sendFor(ctx, s, pethatch.PetHatchCommand{AgentID: id, Caller: by})
	},
	"POST /v1/agents/{id}/handoff": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		var b struct {
			Account string `json:"account"`
		}
		if err := json.NewDecoder(io.LimitReader(body, 1024)).Decode(&b); err != nil || b.Account == "" {
			return badBody(handoffBodyHelp)
		}
		newID, err := bus.Send[agenthandoff.AgentHandoffCommand, string](ctx, s.commands(),
			agenthandoff.AgentHandoffCommand{AgentID: id, Account: b.Account, Caller: by})
		if err != nil {
			return acted(err)
		}
		return callAnswer{code: http.StatusOK, body: map[string]string{"id": newID}}
	},
	"PUT /v1/agents/{id}/rank": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		n, err := readRank(body)
		if err != nil {
			return badBody(err.Error())
		}
		return sendFor(ctx, s, agentrank.AgentRankCommand{AgentID: id, Rank: n, Caller: by})
	},
	"PUT /v1/agents/{id}/project": func(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
		var b struct {
			Project *string `json:"project"`
		}
		raw, _ := io.ReadAll(io.LimitReader(body, 1024))
		if err := json.Unmarshal(raw, &b); err != nil || !bytes.Contains(raw, []byte(`"project"`)) {
			return badBody(projectBodyHelp)
		}
		return sendFor(ctx, s, agentproject.AgentProjectCommand{AgentID: id, Project: b.Project, Caller: by})
	},
}

// promptCall is POST /v1/agents/{id}/prompt: the mode (now by default,
// interrupt with "interrupt": true), the queue position and the text are
// checked before the command goes. Queue mode answers whether the prompt
// was typed in now (200) or kept (202, its id and place); the others 204.
func promptCall(ctx context.Context, s *Server, by access.Caller, id, _ string, body io.Reader) callAnswer {
	var b struct {
		Text      string `json:"text"`
		Interrupt bool   `json:"interrupt"`
		Mode      string `json:"mode"`     // now | interrupt | queue | type ("": now, or interrupt with "interrupt": true)
		Position  string `json:"position"` // queue only: back (default) | front
	}
	if err := json.NewDecoder(io.LimitReader(body, 3*MaxPromptBytes)).Decode(&b); err != nil {
		return badBody(promptBodyHelp)
	}
	mode := prompt.SendMode(b.Mode)
	switch {
	case mode == "" && b.Interrupt:
		mode = prompt.Interrupt
	case mode == "":
		mode = prompt.Now
	case !mode.Valid():
		return badBody(modeHelp)
	case b.Interrupt && mode != prompt.Interrupt:
		return badBody(interruptModeHelp)
	}
	if b.Position != "" && b.Position != "back" && b.Position != "front" {
		return badBody(`"position" is back or front`)
	}
	text, err := CleanPrompt(b.Text)
	if err != nil {
		return badBody(err.Error())
	}
	c := agentprompt.AgentPromptCommand{AgentID: id, Text: text, Mode: mode, Front: b.Position == "front", Caller: by}
	sent, err := bus.Send[agentprompt.AgentPromptCommand, queuesvc.Sent](ctx, s.commands(), c)
	if err != nil || mode != prompt.Queue {
		return acted(err)
	}
	code, note := promptAnswer(c, sent)
	if sent.Now {
		return callAnswer{code: code, body: map[string]any{"status": "sent"}, note: note}
	}
	return callAnswer{code: code, body: map[string]any{"status": "queued", "id": sent.ID, "position": sent.Position}, note: note}
}

// agentRoutes puts the agent calls on the API's mux.
func (s *Server) agentRoutes(mux *http.ServeMux) {
	for route, call := range agentHandlers {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			a := call(r.Context(), s, checked(r), r.PathValue("id"), r.PathValue("qid"), r.Body)
			if a.note != "" {
				auditNote(r, a.note)
			}
			if a.body == nil {
				w.WriteHeader(a.code)
				return
			}
			writeJSON(w, a.code, a.body)
		})
	}
}
