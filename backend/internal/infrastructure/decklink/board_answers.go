package decklink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
)

// errStatuses is Deck Link's error table: each application error a board's
// command can meet, with the status of its Result. The status is the web
// API route's the command stands for, and so is the audit line's: the
// rows are the API's (httpapi). The first row that matches wins; an error
// none matches is 500.
var errStatuses = []errStatus{
	{apperrors.ErrAgentNotFound, http.StatusNotFound},
	{apperrors.ErrStalePrompt, http.StatusConflict},
	{apperrors.ErrBadKey, http.StatusBadRequest},
	{apperrors.ErrAgentHeld, http.StatusConflict},
	{apperrors.ErrQueueFull, http.StatusConflict},
	{apperrors.ErrNoPrompts, http.StatusNotImplemented},
	{apperrors.ErrNoTypeAhead, http.StatusNotImplemented},
	{apperrors.ErrNoQueue, http.StatusNotImplemented},
	{apperrors.ErrNoQueueHere, http.StatusNotFound},
	{apperrors.ErrNoQueued, http.StatusNotFound},
	// The call gave up: nothing failed.
	{context.Canceled, http.StatusServiceUnavailable},
	{context.DeadlineExceeded, http.StatusServiceUnavailable},
	{apperrors.ErrAgentBusy, http.StatusConflict},
	{apperrors.ErrAgentAsking, http.StatusConflict},
	{apperrors.ErrAgentStarting, http.StatusConflict},
	{apperrors.ErrAgentExited, http.StatusConflict},
	{apperrors.ErrReadOnly, http.StatusUnprocessableEntity},
	{apperrors.ErrForbidden, http.StatusForbidden},
	{apperrors.ErrLocalOnly, http.StatusForbidden},
	{apperrors.ErrInvalid, http.StatusBadRequest},
	{apperrors.ErrConflict, http.StatusConflict},
	{apperrors.ErrUnavailable, http.StatusNotImplemented},
	{apperrors.ErrMissing, http.StatusNotFound},
}

// errStatus is one row of the table.
type errStatus struct {
	err  error
	code int
}

// statusOf is the status for a command's error (204: none).
func statusOf(err error) int {
	if err == nil {
		return http.StatusNoContent
	}
	var r *apperrors.Refusal
	if errors.As(err, &r) { // a refusal with its own status: another machine's, or one away
		if r.Status < 400 || r.Status >= 600 {
			return http.StatusBadGateway // never trusted to be an error status
		}
		return r.Status
	}
	for _, s := range errStatuses {
		if errors.Is(err, s.err) {
			return s.code
		}
	}
	return http.StatusInternalServerError
}

// promptAnswer is the status and audit detail of a prompt that went in, as
// POST /v1/agents/{id}/prompt answers it: queue mode says whether it was
// typed in now or kept, and where; the other modes are 204 with no detail.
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

// cleanPrompt checks a prompt's text before it is typed into a terminal
// (prompt.NewText), as the API checks it.
func cleanPrompt(text string) (string, error) {
	t, err := prompt.NewText(text)
	return string(t), err
}

// jsonBody is a command's answer: its status and v as JSON, as the API
// writes it.
func jsonBody(code int, v any) (int, []byte) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	return code, b.Bytes()
}

// errorBody is a failed command's answer: {"error": msg}.
func errorBody(code int, msg string) (int, []byte) {
	return jsonBody(code, map[string]string{"error": msg})
}

// queuedPrompt is one row of a queue list, as GET /v1/agents/{id}/queue
// answers it.
type queuedPrompt struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	By       string    `json:"by"`
	QueuedAt time.Time `json:"queuedAt"`
}

// queueBody is a queue list's answer: the prompts queued for the agent,
// next first.
func queueBody(l []queuesvc.Queued) any {
	out := make([]queuedPrompt, 0, len(l))
	for _, it := range l {
		out = append(out, queuedPrompt{ID: it.ID, Text: it.Text, By: it.By, QueuedAt: it.QueuedAt})
	}
	return map[string]any{"queue": out}
}

// hatsBody is a hat list's answer, as GET /v1/hats answers it.
func hatsBody(l agentsvc.HatList) any {
	return map[string]any{"shapes": l.Shapes, "colors": l.Colors, "overrides": l.Overrides}
}

// accountInfo is one row of the accounts a board reads (GET /v1/accounts).
type accountInfo struct {
	Name    string `json:"name"`
	Color   string `json:"color"`
	Default bool   `json:"default"` // new agents start in it
}

// accountList is the configured Claude accounts; empty while there is only
// one (nothing to choose between).
func accountList() []accountInfo {
	out := []accountInfo{}
	if !accounts.InUse() {
		return out
	}
	def := accounts.Default().Name
	for _, a := range accounts.List() {
		out = append(out, accountInfo{Name: a.Name, Color: a.Color, Default: a.Name == def})
	}
	return out
}

// deckCalls runs a board's commands over the deck's Core.
type deckCalls struct{ Core }

// seen marks the board that called as active.
func (s deckCalls) seen(d devices.Device) {
	if r := s.BoardRegistry(); r != nil {
		r.Seen(d.Name)
	}
}
