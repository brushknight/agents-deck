package sessions

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Reset starts the tail over: no offset, no usage and no partial line left
// from the transcript read before.
func TestTranscriptTailReset(t *testing.T) {
	tail := TranscriptTail{Offset: 4096, Pending: `{"type":"assistant","message":{"id":"m`}
	tail.SetUsage("m1", "claude-opus-5-5", model.Tokens{Input: 10, Output: 100})
	tail.Reset()
	if !reflect.DeepEqual(tail, TranscriptTail{}) {
		t.Fatalf("after Reset: %+v", tail)
	}
}

// Totals prices the messages in message id order on every call, so the same
// transcript gives the same cost to the last digit.
func TestTranscriptTailTotalsInIDOrder(t *testing.T) {
	var tail TranscriptTail
	for _, i := range []int{7, 2, 11, 0, 5, 9, 3, 10, 1, 8, 4, 6} {
		id := fmt.Sprintf("msg_%02d", i)
		tail.SetUsage(id, id, model.Tokens{Input: int64(i + 1)}) // the model name is the id
	}
	for range 20 {
		var order []string
		sum, _ := tail.Totals(func(modelID string, _ model.Tokens) float64 {
			order = append(order, modelID)
			return 0
		})
		if len(order) != 12 || !slices.IsSorted(order) {
			t.Fatalf("priced in this order: %v", order)
		}
		if sum.Input != 78 {
			t.Fatalf("input %d, want 78", sum.Input)
		}
	}
}
