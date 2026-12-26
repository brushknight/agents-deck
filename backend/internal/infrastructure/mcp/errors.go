package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// statuses is MCP's error table: each application error a tool can meet,
// with the HTTP status of the web API's route the tool stands for. A tool's
// audit line names that status, and a tool's error reads it (403: a scope
// too narrow). The first row that matches wins; an error none matches is
// 500. The rows are the API's (httpapi), so the lines stay the API's.
var statuses = []status{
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

// status is one row of the table.
type status struct {
	err  error
	code int
}

// statusOf is the status for a tool's error (204: none).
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
	for _, s := range statuses {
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

// writeJSON answers code with v as JSON.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError answers code with {"error": msg}.
func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// errorBody is what writeError writes, for an answer passed on.
func errorBody(code int, msg string) (int, []byte) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(map[string]string{"error": msg})
	return code, b.Bytes()
}

// cleanPrompt checks a prompt's text before it is typed into a terminal
// (prompt.NewText), as the API checks it.
func cleanPrompt(text string) (string, error) {
	t, err := prompt.NewText(text)
	return string(t), err
}

// queuedPrompt is one row of GET /v1/agents/{id}/queue, as another machine
// answers it.
type queuedPrompt struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	By       string    `json:"by"`
	QueuedAt time.Time `json:"queuedAt"`
}
