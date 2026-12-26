package feeddb_test

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// A feed kept under older merge rules (replica.Rules) is sent to every
// machine again, and takes every machine's in again, once: the first
// start of a build with new rules. The next start sends only what changed.
func TestNewMergeRulesSendEverythingAgainOnce(t *testing.T) {
	a, b := newMachine(t, "studio"), newMachine(t, "attic")
	if err := a.f.Put("project", "p1/name", "web"); err != nil {
		t.Fatal(err)
	}
	if err := b.f.Put("project", "p2/name", "shop"); err != nil {
		t.Fatal(err)
	}
	both(t, a, b)
	both(t, a, b) // each passes back what it took in, once
	if n, _ := a.f.Next("attic"); len(n.Entries) != 0 {
		t.Fatalf("still sending after the sync: %d", len(n.Entries))
	}

	// The file as an older build left it: no rules kept.
	if err := a.f.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := feeddb.Open(a.path)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Rules(); got != replica.Rules {
		t.Fatalf("rules kept: %d, want %d", got, replica.Rules)
	}
	if err := db.SetRules(1); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	a.open(t)
	if n, _ := a.f.Next("attic"); len(n.Entries) != 2 || n.Have != 0 {
		t.Fatalf("after the update studio sends %d entries (want all, 2) and says it has attic's feed up to %d (want 0)", len(n.Entries), n.Have)
	}
	both(t, a, b)
	both(t, a, b)
	if l := list(t, a, "project"); l["p2/name"] != `"shop"` {
		t.Fatalf("studio lost attic's project: %v", l)
	}

	// Started again on the same rules: nothing goes again.
	if err := a.f.Close(); err != nil {
		t.Fatal(err)
	}
	a.open(t)
	if n, _ := a.f.Next("attic"); len(n.Entries) != 0 {
		t.Fatalf("a restart sent %d entries again", len(n.Entries))
	}
}
