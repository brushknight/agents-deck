package server

import (
	"errors"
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
		if got := deviceStatus(c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}
