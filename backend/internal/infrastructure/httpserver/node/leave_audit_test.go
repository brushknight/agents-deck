package node

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
)

// A removed machine that says goodbye before its removal is acted on here
// is forgotten as removed, with who removed it, not as having left.
func TestLeaveAfterTheRemovalRecordSaysWhoRemovedIt(t *testing.T) {
	attic, garage := testManager(t, "attic"), testManager(t, "garage")
	d := linkAs(t, attic, garage, access.Admin)
	attic.members = map[string]workspace.Member{
		"garage": {Name: "garage", CAFingerprint: garage.CA.Fingerprint(), AddedBy: "studio", Removed: true},
	}
	w := httptest.NewRecorder()
	attic.ServeLeave(w, httptest.NewRequest("POST", "/node/v1/leave", strings.NewReader(`{"why":"left"}`)), d)
	if _, ok := attic.Get("garage"); ok {
		t.Fatalf("garage still linked: %d %s", w.Code, w.Body)
	}
	log, _ := os.ReadFile(attic.Audit.Path)
	if !strings.Contains(string(log), "removed from the workspace by studio") {
		t.Errorf("audit: %s", log)
	}
}

// A removal record naming another CA than the one the machine is linked
// with here isn't its removal: the goodbye is logged as leaving.
func TestLeaveWithARemovalOfAnotherCASaysLeft(t *testing.T) {
	attic, garage := testManager(t, "attic"), testManager(t, "garage")
	d := linkAs(t, attic, garage, access.Admin)
	attic.members = map[string]workspace.Member{
		"garage": {Name: "garage", CAFingerprint: "sha256:01", AddedBy: "studio", Removed: true},
	}
	w := httptest.NewRecorder()
	attic.ServeLeave(w, httptest.NewRequest("POST", "/node/v1/leave", strings.NewReader(`{"why":"left"}`)), d)
	log, _ := os.ReadFile(attic.Audit.Path)
	if strings.Contains(string(log), "removed from the workspace by studio") || !strings.Contains(string(log), "left the workspace") {
		t.Errorf("audit: %s", log)
	}
}
