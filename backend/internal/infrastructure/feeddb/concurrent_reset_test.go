package feeddb_test

import (
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// Two Resets at once (two machines answer 410 together, or Leave races a
// 410), the first one's OnReset hook writing back: the second waits for
// the first to finish, and both return.
func TestConcurrentResetsWithAWritingHookBothFinish(t *testing.T) {
	a := newMachine(t, "studio")
	must(t, a.f.Put("project", "p", "web"))
	inAfter := make(chan struct{}, 2)
	var once sync.Once
	a.f.OnReset(func(feed.ResetReason) {
		once.Do(func() {
			inAfter <- struct{}{}
			time.Sleep(300 * time.Millisecond) // the second Reset gets mu meanwhile
		})
		_ = a.f.Put("project", "p", "web")
	})
	done := make(chan error, 2)
	go func() { done <- a.f.Reset(feed.ResetStale) }()
	<-inAfter
	go func() { done <- a.f.Reset(feed.ResetStale) }()
	for range 2 {
		select {
		case err := <-done:
			must(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("two concurrent Resets deadlocked")
		}
	}
}

// A refusal of a copy already replaced (a second 410 for the old epoch)
// doesn't empty the feed again: what was written since stays.
func TestResetForAnOldEpochKeepsTheNewCopy(t *testing.T) {
	a := newMachine(t, "studio")
	old := a.f.Epoch()
	did, err := a.f.ResetEpoch(old, feed.ResetStale)
	if err != nil || !did {
		t.Fatalf("first 410: reset %v, %v", did, err)
	}
	must(t, a.f.Put("project", "p", "web"))
	did, err = a.f.ResetEpoch(old, feed.ResetStale)
	if err != nil || did {
		t.Fatalf("second 410 for the old copy: reset %v, %v, want none", did, err)
	}
	if _, ok := list(t, a, "project")["p"]; !ok {
		t.Fatal("a write after the first reset was wiped by a 410 for the old copy")
	}
}
