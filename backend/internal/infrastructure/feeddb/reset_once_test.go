package feeddb_test

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// What a reset keeps (OnResetKeep) is in the feed's file in the same
// transaction that empties it: a stop the moment the reset is done (an
// OnReset hook here, reading the file as a restart would) finds this
// machine's own records there, and the rest gone.
func TestResetKeepsInOneTransaction(t *testing.T) {
	a := newMachine(t, "studio")
	must(t, a.f.Put("project", "mine", "web"))
	must(t, a.f.Put("project", "theirs", "shop"))
	a.f.OnResetKeep(func(why feed.ResetReason) []feed.Op {
		var v string
		ok, err := a.f.Get("project", "mine", &v)
		if err != nil || !ok {
			t.Errorf("keep read: %v %v", ok, err)
		}
		return []feed.Op{feed.PutOp("project", "mine", v)}
	})
	var onDisk map[string]bool
	a.f.OnReset(func(feed.ResetReason) {
		db, err := feeddb.Open(a.path) // a second handle: what a restart now would find
		if err != nil {
			t.Error(err)
			return
		}
		defer db.Close()
		es, _, _, err := db.Since(0, 1000)
		if err != nil {
			t.Error(err)
			return
		}
		onDisk = map[string]bool{}
		for _, e := range es {
			onDisk[e.Key] = true
		}
	})
	before := a.f.Epoch()
	must(t, a.f.Reset(feed.ResetLeft))
	if !onDisk["mine"] || onDisk["theirs"] {
		t.Errorf("on disk at the reset: %v, want mine only", onDisk)
	}
	if a.f.Epoch() == before {
		t.Error("the copy wasn't named anew")
	}
	got := list(t, a, "project")
	if len(got) != 1 {
		t.Errorf("after: %v", got)
	}
}
