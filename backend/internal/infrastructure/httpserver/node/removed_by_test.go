package node

import (
	"context"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// A removal signed by loft (act scope) but relabelled as written by studio
// (admin here) fails its signature: no name is planted.
func TestRelabelledRemovalNamesNoOne(t *testing.T) {
	m, studio, loft := testManager(t, "attic"), testManager(t, "studio"), testManager(t, "loft")
	linkAs(t, m, studio, access.Admin)
	linkAs(t, m, loft, access.Act)
	m.ensureSelf()
	r, err := loft.removal("attic", m.CA.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	r.AddedBy = "studio"
	if _, err := m.takeMember(r); err == nil {
		t.Fatal("a relabelled removal was taken")
	}
	m.applyRemovals(context.Background())
	if by, _ := m.RemovedBy(); by != "" {
		t.Errorf("removed by %q on a forged record", by)
	}
}

// Once removed and on its own: no workspace problem (no doctor warning,
// nothing in status), and leave clears it.
func TestRemovedIsNoProblemAndLeaveClearsIt(t *testing.T) {
	m, studio := testManager(t, "attic"), testManager(t, "studio")
	linkAs(t, m, studio, access.Admin)
	m.ensureSelf()
	r, err := studio.removal("attic", m.CA.Fingerprint())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.takeMember(r); err != nil {
		t.Fatal(err)
	}
	m.applyRemovals(context.Background())
	if ps := diagnostics.WorkspaceProblemsOf(m.WorkspaceFacts()); len(ps) != 0 {
		t.Errorf("a removal is a workspace problem (a doctor warning, in status): %+v", ps)
	}
	if by, _ := m.RemovedBy(); by != "studio" {
		t.Fatalf("removed by %q", by)
	}
	_, _ = m.Leave(context.Background()) // the person clears it
	if by, _ := m.RemovedBy(); by != "" {
		t.Errorf("leave on its own didn't clear it: removed by %q", by)
	}
}
