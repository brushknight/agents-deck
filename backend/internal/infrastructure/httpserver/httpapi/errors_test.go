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
		if got := DeviceStatusOf(c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}

// An error that carries two kinds answers as it did before the registry: the
// /v1 calls in their order, pairing in its own (a refusal wrapping a bad
// request is 403 there, 400 on a call). The other side's errors are 500.
func TestTwoKinds(t *testing.T) {
	x := errors.New("no")
	two := func(a, b error) error { return fmt.Errorf("%w: %w", a, b) }
	for _, c := range []struct {
		err          error
		call, device int
	}{
		{apperrors.Refused(apperrors.Invalid(x)), 400, 403},
		{apperrors.Invalid(apperrors.Refused(x)), 400, 403},
		{apperrors.Refused(apperrors.ErrUnknownDevice), 500, 403},
		{apperrors.Invalid(apperrors.ErrUnknownDevice), 400, 400},
		{two(apperrors.ErrUnknownDevice, apperrors.ErrNoListener), 500, 503},
		{two(apperrors.Refused(x), apperrors.ErrNoListener), 500, 503},
		{two(apperrors.Invalid(x), apperrors.ErrBadPairingCode), 400, 401},
		{two(apperrors.Refused(x), apperrors.ErrBadPairingCode), 500, 401},
		{apperrors.Invalid(apperrors.ErrAgentNotFound), 404, 400},
		{apperrors.Refused(apperrors.ErrAgentNotFound), 404, 403},
		{apperrors.Refused(context.Canceled), 503, 403},
		{apperrors.Invalid(context.Canceled), 503, 400},
		{apperrors.Invalid(apperrors.ErrForbidden), 403, 400},
		{apperrors.Invalid(apperrors.ErrConflict), 400, 400},
		{apperrors.Invalid(apperrors.ErrMissing), 400, 400},
		{apperrors.Refused(apperrors.ErrMissing), 404, 403},
		{two(apperrors.ErrForbidden, apperrors.ErrUnknownDevice), 403, 404},
		{apperrors.ErrNoListener, 500, 503},
		{apperrors.ErrBadPairingCode, 500, 401},
		{apperrors.Refused(x), 500, 403},
		{apperrors.ErrUnknownDevice, 500, 404},
		{apperrors.ErrAgentNotFound, 404, 500},
		{context.Canceled, 503, 500},
		{apperrors.ErrForbidden, 403, 500},
	} {
		if got := StatusOf(c.err); got != c.call {
			t.Errorf("call %v: %d, want %d", c.err, got, c.call)
		}
		if got := DeviceStatusOf(c.err); got != c.device {
			t.Errorf("pairing %v: %d, want %d", c.err, got, c.device)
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

// A refusal answers with its own status when it is an error status, else
// 502: a status another machine sent is never written as it is.
func TestRefusalStatus(t *testing.T) {
	for code, want := range map[int]int{403: 403, 503: 503, 599: 599, 1000: 502, 0: 502, 200: 502, 399: 502, 600: 502} {
		if got := StatusOf(fmt.Errorf("wrapped: %w", apperrors.Refuse(code, "no"))); got != want {
			t.Errorf("%d: %d, want %d", code, got, want)
		}
	}
}
