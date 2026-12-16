package boarddesk

import (
	"testing"
	"time"
)

// A borrow lends the port for what it asks, 30 minutes at most: asking for
// a day, or for nothing, still gives it back to Deck Link after 30 minutes.
func TestBorrowCappedAt30Minutes(t *testing.T) {
	for seconds, want := range map[int]time.Duration{
		5: 5 * time.Second, 1800: 30 * time.Minute, 1801: 30 * time.Minute, 99999: 30 * time.Minute,
		0: 30 * time.Minute, -3: 30 * time.Minute,
	} {
		if got := borrowFor(seconds); got != want {
			t.Errorf("borrow for %d seconds lends it for %v, want %v", seconds, got, want)
		}
	}
}
