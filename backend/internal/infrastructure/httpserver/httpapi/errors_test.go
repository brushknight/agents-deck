package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
)

// The device service's errors answer with the statuses they had before it.
func TestDeviceStatus(t *testing.T) {
	other := errors.New("disk full")
	for _, c := range []struct {
		err  error
		want int
	}{
		{apperrors.ErrNoListener, http.StatusServiceUnavailable},
		{apperrors.ErrBadPairingCode, http.StatusUnauthorized},
		{apperrors.Refused(other), http.StatusForbidden},
		{apperrors.Refused(apperrors.ErrUnknownDevice), http.StatusForbidden}, // a board gone while it paired
		{apperrors.Invalid(other), http.StatusBadRequest},
		{apperrors.ErrUnknownDevice, http.StatusNotFound},
		{other, http.StatusInternalServerError},
	} {
		if got := StatusOf(c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}

// Each application error the API answers, with its status; one wrapped
// keeps it.
func TestStatusOf(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{nil, http.StatusNoContent},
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
		{context.Canceled, http.StatusServiceUnavailable},
		{context.DeadlineExceeded, http.StatusServiceUnavailable},
		{apperrors.ErrAgentBusy, http.StatusConflict},
		{apperrors.ErrAgentAsking, http.StatusConflict},
		{apperrors.ErrAgentStarting, http.StatusConflict},
		{apperrors.ErrAgentExited, http.StatusConflict},
		{apperrors.ErrReadOnly, http.StatusUnprocessableEntity},
		{apperrors.ErrForbidden, http.StatusForbidden},
		{apperrors.ErrLocalOnly, http.StatusForbidden},
		{apperrors.Invalid(errors.New("no")), http.StatusBadRequest},
		{apperrors.With(apperrors.ErrConflict, "Agent pets is off"), http.StatusConflict},
		{apperrors.With(apperrors.ErrUnavailable, "no hats here"), http.StatusNotImplemented},
		{apperrors.With(apperrors.ErrMissing, "no such link"), http.StatusNotFound},
		{fmt.Errorf("typing: %w", apperrors.ErrReadOnly), http.StatusUnprocessableEntity},
		{fmt.Errorf("gave up: %w: %w", context.Canceled, apperrors.ErrAgentBusy), http.StatusServiceUnavailable},
	} {
		if got := StatusOf(c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}
