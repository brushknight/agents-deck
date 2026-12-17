package devices

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

func TestTokens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp-tokens.json")
	s := &Tokens{Path: path, Files: filestore.JSON{}}
	secret, tok, err := s.Create("claude-main", access.Act)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(secret, TokenPrefix) || len(secret) != len(TokenPrefix)+64 || tok.Scope != access.Act {
		t.Fatalf("token %q %+v", secret, tok)
	}
	// Only the hash is stored.
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), secret) || !strings.Contains(string(b), HashToken(secret)) {
		t.Fatalf("stored: %s", b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// The listing never carries hashes.
	for _, l := range s.List() {
		if l.Hash != "" {
			t.Error("hash in the list")
		}
	}
	// Found again from a fresh load, and only with the right secret.
	s2 := &Tokens{Path: path, Files: filestore.JSON{}}
	if got, ok := s2.Check(secret); !ok || got.Name != "claude-main" || got.Identity().Name != "mcp:claude-main" || got.Identity().Scope != access.Act {
		t.Fatalf("check: %+v %v", got, ok)
	}
	for _, bad := range []string{"", secret[:len(secret)-1] + "0", strings.TrimPrefix(secret, TokenPrefix), HashToken(secret)} {
		if _, ok := s2.Check(bad); ok && bad != secret {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, _, err := s2.Create("claude-main", access.View); err == nil {
		t.Error("a second active token with the same name")
	}
	for _, bad := range []string{"x/y", "", "   "} {
		if _, _, err := s2.Create(bad, access.View); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if _, _, err := s2.Create("other", access.Scope("root")); err == nil {
		t.Error("scope root accepted")
	}
	// Revoked: refused at once, listed as revoked, the name free again.
	if err := s2.Revoke("claude-main"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Check(secret); ok {
		t.Fatal("revoked token works")
	}
	if _, ok := (&Tokens{Path: path, Files: filestore.JSON{}}).Check(secret); ok {
		t.Fatal("revoked token works after a reload")
	}
	if l := s2.List(); len(l) != 1 || !l[0].Revoked {
		t.Fatalf("list: %+v", l)
	}
	if _, _, err := s2.Create("claude-main", access.Admin); err != nil {
		t.Fatalf("name after revoke: %v", err)
	}
	if err := s2.Remove("claude-main"); err != nil || len(s2.List()) != 0 {
		t.Fatalf("remove: %v %+v", err, s2.List())
	}
	if err := s2.Revoke("nope"); err != ErrUnknown {
		t.Errorf("revoke unknown: %v", err)
	}
	s2.Used("nope") // no panic
}

// A token's name is free text: spaces, capitals, dots; no control
// characters or "/"; unique ignoring capitals.
func TestTokenNames(t *testing.T) {
	s := &Tokens{Path: filepath.Join(t.TempDir(), "mcp-tokens.json"), Files: filestore.JSON{}}
	if _, tok, err := s.Create("  Fable 5.2 orchestrator ", access.Act); err != nil || tok.Name != "Fable 5.2 orchestrator" {
		t.Fatalf("free text: %+v %v", tok, err)
	}
	if _, _, err := s.Create("fable 5.2 ORCHESTRATOR", access.Act); err == nil {
		t.Error("same name in other capitals was accepted")
	}
	for _, bad := range []string{"", "a/b", "bell\x07", strings.Repeat("x", 65)} {
		if _, _, err := s.Create(bad, access.Act); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if err := s.Revoke("FABLE 5.2 orchestrator"); err != nil {
		t.Errorf("revoke ignoring capitals: %v", err)
	}
}

// A revoked token keeps only a mark of its hash, who revoked it and when:
// enough to tell whoever still sends it, never to let it in.
func TestRevokedTokenIsKnownNotLetIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp-tokens.json")
	s := &Tokens{Path: path, Files: filestore.JSON{}}
	secret, _, err := s.Create("night-runner", access.Act)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Revoked(secret); ok {
		t.Fatal("an active token reads as revoked")
	}
	if err := s.RevokeBy("night-runner", "local"); err != nil {
		t.Fatal(err)
	}
	reloaded := &Tokens{Path: path, Files: filestore.JSON{}}
	if _, ok := reloaded.Check(secret); ok {
		t.Fatal("revoked token works")
	}
	r, ok := reloaded.Revoked(secret)
	if !ok || r.Name != "night-runner" || r.RevokedBy != "local" || r.RevokedAt.IsZero() || r.Mark != "" || r.Hash != "" {
		t.Fatalf("revoked: %+v %v", r, ok)
	}
	if _, ok := reloaded.Revoked(TokenPrefix + strings.Repeat("0", 64)); ok {
		t.Error("a token nobody made reads as revoked")
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), HashToken(secret)) {
		t.Errorf("the whole hash is still saved:\n%s", b)
	}
	for _, l := range reloaded.List() {
		if l.Mark != "" {
			t.Errorf("list shows the mark: %+v", l)
		}
	}
	// Revoking again keeps the first time and who did it.
	if err := reloaded.RevokeBy("night-runner", "web"); err != nil {
		t.Fatal(err)
	}
	if r2, _ := reloaded.Revoked(secret); r2.RevokedBy != "local" || !r2.RevokedAt.Equal(r.RevokedAt) {
		t.Errorf("revoked again: %+v", r2)
	}
}
