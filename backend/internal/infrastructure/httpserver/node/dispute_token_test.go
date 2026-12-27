package node

// A dispute survives a restart, and the machine that took the name first
// clears it by joining with its token.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

func disputeSetup(t *testing.T) (attic, garage, evil, studio, fake *Manager, token string) {
	attic, garage, evil, studio = sealedNamed(t, "attic"), sealedNamed(t, "garage"), sealedNamed(t, "evil"), sealedNamed(t, "studio")
	fake = sealedNamed(t, "studio")
	attic.Devices = &devices.Registry{Path: filepath.Join(attic.Dir, "devices.json"), Files: filestore.JSON{}}
	for _, x := range []*Manager{garage, evil} {
		if err := attic.put(Machine{Name: x.Name, CA: string(x.CA.PEM), CAFingerprint: x.CA.Fingerprint()}); err != nil {
			t.Fatal(err)
		}
	}
	fr, err := evil.record("studio", string(fake.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(introduction{Member: fr})
	code, out := attic.serveIntroduce(devices.Device{Name: "evil", Kind: devices.Node, Scope: access.Admin}, body)
	a, ok := out.(introAnswer)
	if code != 200 || !ok || a.Token == "" {
		t.Fatalf("pre-emptive introduction: %d %v", code, out)
	}
	time.Sleep(5 * time.Millisecond)
	r, err := garage.record("studio", string(studio.CA.PEM), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = attic.takeMember(r) // conflict: disputed
	if _, ok := attic.feedCAs()["studio"]; ok {
		t.Fatal("setup: studio should be disputed")
	}
	return attic, garage, evil, studio, fake, a.Token
}

// The dispute now survives a restart.
func TestDisputeSurvivesRestart(t *testing.T) {
	attic, _, _, _, _, _ := disputeSetup(t)
	again := &Manager{Name: "attic", CA: attic.CA, Path: attic.Path, Audit: attic.Audit}
	again.Dir = attic.Dir
	if _, ok := again.feedCAs()["studio"]; ok {
		t.Errorf("RESTART: the dispute is forgotten")
	}
}

// The pre-empter keeps the token attic gave it before the dispute, and
// joins attic as "studio" with it: linking clears the dispute (put ->
// undispute), and evil's CA is now pinned for studio.
func TestPreempterJoinsWithItsTokenAndClearsTheDispute(t *testing.T) {
	attic, _, _, _, fake, token := disputeSetup(t)
	_, csr, err := newKeyAndCSR("studio")
	if err != nil {
		t.Fatal(err)
	}
	proof, err := JoinProof(fake.CA, token, "studio", string(csr))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(joinRequest{Token: token, Proof: proof, Name: "studio", CSR: string(csr), CA: string(fake.CA.PEM)})
	req := httptest.NewRequest(http.MethodPost, "/node/v1/join", bytes.NewReader(b))
	req.RemoteAddr = "192.0.2.9:5000"
	w := httptest.NewRecorder()
	attic.ServeJoin(w, req)
	t.Logf("join with the token: %d %s", w.Code, w.Body.String())
	if w.Code != http.StatusConflict {
		t.Errorf("a token join for a disputed name: %d, want 409", w.Code)
	}
	if attic.feedCAs()["studio"] == string(fake.CA.PEM) {
		t.Errorf("UNDISPUTED: evil joined attic as studio with its pre-dispute token; attic now checks studio against evil's CA")
	}
	if attic.Notes()["studio"].Disputed == nil {
		t.Error("the dispute was cleared")
	}
	// Its token was spent when the name became disputed.
	attic.wmu.Lock()
	n := 0
	for _, it := range attic.loadIntros().Issued {
		if it.Name == "studio" {
			n++
		}
	}
	attic.wmu.Unlock()
	if n != 0 {
		t.Errorf("%d tokens for studio left after the dispute", n)
	}
}
