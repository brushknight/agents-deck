package apperrors

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
)

// The re-exports are the same values, so errors.Is matches either name.
func TestReexportsAreTheSameValues(t *testing.T) {
	if ErrNoBootloader != flasher.ErrNoBootloader {
		t.Error("ErrNoBootloader")
	}
}
