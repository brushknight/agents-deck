package apperrors

import (
	"testing"

	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

func TestUpdateErrorsAreTheRules(t *testing.T) {
	if ErrNoReleaseKey != updaterule.ErrNoReleaseKey || ErrNotSelfUpdating != updaterule.ErrNotSelfUpdating {
		t.Error("the update errors aren't domain/update's")
	}
}
