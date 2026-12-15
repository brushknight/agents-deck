package apperrors

import (
	"errors"
	"testing"
)

// An error said in a service's words is of its kind and reads as said.
func TestWith(t *testing.T) {
	err := With(ErrConflict, "Agent pets is off")
	if !errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) || err.Error() != "Agent pets is off" {
		t.Errorf("%v", err)
	}
}
