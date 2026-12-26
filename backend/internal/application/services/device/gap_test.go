package device

import (
	"bytes"
	"errors"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Only the whole code pairs: not a part of it, not a longer one, not another case.
func TestOnlyTheWholeCodePairs(t *testing.T) {
	f := newFixture(t, true)
	if _, _, err := f.svc.Code("desk-panel", access.Act); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"code-", "c", "code-1 ", "code-11", "CODE-1", " code-1"} {
		if _, err := f.svc.Pair(code, csr); !errors.Is(err, apperrors.ErrBadPairingCode) {
			t.Errorf("%q paired: %v", code, err)
		}
	}
	if _, err := f.svc.Pair("code-1", csr); err != nil {
		t.Errorf("the code after wrong guesses: %v", err)
	}
}

// A token's secret goes to the caller once, and nowhere else: not the log,
// not the audit log, not the file.
func TestTokenSecretStaysOut(t *testing.T) {
	f := newFixture(t, true)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	secret, _, err := f.svc.CreateToken("robot", access.Act)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.svc.RevokeToken("robot", "local")
	_ = f.svc.RemoveToken("robot")
	if strings.Contains(logged.String(), secret) {
		t.Error("the secret is in the log")
	}
	for _, e := range *f.audit {
		if strings.Contains(e.Action+e.Detail+e.Device, secret) {
			t.Errorf("the secret is in the audit log: %+v", e)
		}
	}
}

// Revoking a token stops it at once.
func TestRevokedTokenStopsAtOnce(t *testing.T) {
	f := newFixture(t, true)
	secret, _, err := f.svc.CreateToken("robot", access.Act)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.svc.d.Tokens.Check(secret); !ok {
		t.Fatal("the new token doesn't work")
	}
	if err := f.svc.RevokeToken("robot", "local"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.svc.d.Tokens.Check(secret); ok {
		t.Fatal("a revoked token still works")
	}
}
