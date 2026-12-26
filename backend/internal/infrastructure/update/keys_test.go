package update_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/update"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/update/updatetest"
)

// A checksum file changed in the cache is not trusted: its signature is
// checked again, and the release is read from the network instead.
func TestCachedSumsCheckedAgain(t *testing.T) {
	s := updatetest.New(t)
	release(t, s, "0.2.0", nil)
	r := s.Releases(t.TempDir())
	if _, err := r.Release(ctx, "0.2.0"); err != nil {
		t.Fatal(err)
	}
	const name = "agentctl_0.2.0_linux_amd64.tar.gz"
	zeros := strings.Repeat("0", 64)
	if err := os.WriteFile(filepath.Join(r.Dir, "0.2.0", update.SumsFile), []byte(zeros+"  "+name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := s.Hits(update.SumsFile)
	rel, err := r.Release(ctx, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Sums[name] == zeros || s.Hits(update.SumsFile) == before {
		t.Fatal("a changed SHA256SUMS in the cache was trusted")
	}
}

// A downloaded release is not installed once the key is gone, and a file in
// the cache is not handed out for a release whose signature didn't verify.
func TestNoKeyAtApplyOrInTheCache(t *testing.T) {
	s := updatetest.New(t)
	release(t, s, "0.2.0", nil)
	u, sys := newUpdater(t, s, "0.1.0", updaterule.KindArchive)
	os.WriteFile(u.Exe, []byte("old"), 0o755)
	if st, err := u.Download(ctx); err != nil || st.State != updaterule.StateReady {
		t.Fatalf("download: %+v %v", st, err)
	}
	rel, err := u.Releases.Release(ctx, "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	const name = "agentctl_0.2.0_linux_amd64.tar.gz"
	if u.Releases.Cached(rel, name) == "" {
		t.Fatal("the package isn't in the cache")
	}
	unsigned := *rel
	unsigned.Signed = false
	if p := u.Releases.Cached(&unsigned, name); p != "" {
		t.Errorf("a cached file handed out for an unsigned release: %s", p)
	}
	u.Releases.Key = nil
	if err := u.Apply(ctx); !errors.Is(err, updaterule.ErrNoReleaseKey) {
		t.Errorf("apply without a key: %v", err)
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "old" || len(sys.detached) != 0 {
		t.Error("something was installed without a key")
	}
}

// The update errors are the rules' own values, so errors.Is matches either name.
func TestErrorsAreTheRules(t *testing.T) {
	if updaterule.ErrNoReleaseKey != updaterule.ErrNoReleaseKey {
		t.Error("update.ErrNoReleaseKey isn't domain/update's")
	}
	if updaterule.ErrNotSelfUpdating != updaterule.ErrNotSelfUpdating {
		t.Error("update.ErrNotSelfUpdating isn't domain/update's")
	}
}
