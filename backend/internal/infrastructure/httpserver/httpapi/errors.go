// Package httpapi is what the /v1 handlers share: who asks (the caller the
// listener checked), the detail of a call's audit line, JSON answers, the
// words for a body a route can't take, and the error registry that turns an
// application error into an HTTP status.
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
)

// statuses is the error registry: each application error the deck answers
// over HTTP, with its status. The first that matches wins; an error none
// matches is 500. The /v1 calls, another machine's answers and the audit
// lines read this table; pairing reads deviceStatuses. MCP and Deck Link keep
// tables of their own (a test holds each to this one), and so does the
// management API (httpserver/admin, the board desk).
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
	// The caller went away or gave up: nothing failed.
	{context.Canceled, http.StatusServiceUnavailable},
	{context.DeadlineExceeded, http.StatusServiceUnavailable},
	{apperrors.ErrAgentBusy, http.StatusConflict},
	{apperrors.ErrAgentAsking, http.StatusConflict},
	{apperrors.ErrAgentStarting, http.StatusConflict},
	{apperrors.ErrAgentExited, http.StatusConflict},
	// The session can't be typed into from the deck (another terminal or app).
	{apperrors.ErrReadOnly, http.StatusUnprocessableEntity},
	{apperrors.ErrForbidden, http.StatusForbidden},
	{apperrors.ErrLocalOnly, http.StatusForbidden},
	{apperrors.ErrInvalid, http.StatusBadRequest},
	{apperrors.ErrConflict, http.StatusConflict},
	{apperrors.ErrUnavailable, http.StatusNotImplemented},
	{apperrors.ErrMissing, http.StatusNotFound},
}

// deviceStatuses is the registry for the device service's errors (pairing
// over the network and over USB serial), in its own order: an error that
// carries two kinds answers with the first here, so a refusal that wraps a
// bad request stays 403. An error none matches is 500.
var deviceStatuses = []status{
	{apperrors.ErrNoListener, http.StatusServiceUnavailable},
	{apperrors.ErrBadPairingCode, http.StatusUnauthorized},
	{apperrors.ErrRefused, http.StatusForbidden}, // before ErrUnknownDevice: a board gone while it paired is refused
	{apperrors.ErrInvalid, http.StatusBadRequest},
	{apperrors.ErrUnknownDevice, http.StatusNotFound},
}

// status is one row of a registry.
type status struct {
	err  error
	code int
}

// StatusOf is the HTTP status for an action's error (204: none).
// A refusal with its own status (another machine's answer, or a machine
// out of reach) answers with that status when it is an error status (400
// to 599), else 502: what another machine says is never trusted to be one.
func StatusOf(err error) int {
	var r *apperrors.Refusal
	if errors.As(err, &r) {
		if r.Status < 400 || r.Status >= 600 {
			return http.StatusBadGateway
		}
		return r.Status
	}
	return lookup(statuses, err)
}

// DeviceStatusOf is the HTTP status for an error of the device service
// (204: none).
func DeviceStatusOf(err error) int { return lookup(deviceStatuses, err) }

// lookup is the status of the first row err matches.
func lookup(rows []status, err error) int {
	if err == nil {
		return http.StatusNoContent
	}
	for _, s := range rows {
		if errors.Is(err, s.err) {
			return s.code
		}
	}
	return http.StatusInternalServerError
}

// Act answers an action: 204 when it ran, else its status and
// {"error": its words}.
func Act(w http.ResponseWriter, err error) {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	WriteError(w, StatusOf(err), err.Error())
}
