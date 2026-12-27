package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
)

// The daemon is the handover's Mover, every method of it.
var _ controller.Mover = (*Daemon)(nil)

// Land holds the repository the starts see: a start in another folder of
// it is refused until the handover lets go. git doesn't run.
func TestLandHoldsTheRepositoryForStarts(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600)
	sub := filepath.Join(root, "web")
	os.MkdirAll(sub, 0o700)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true"}
	release, ok := d.Land(root)
	if !ok {
		t.Fatal("not held")
	}
	if _, ok := d.Land(sub); ok {
		t.Error("a second handover into the same repository was let in")
	}
	if _, err := d.Create(controller.CreateOpts{Dir: sub, Tool: "shell"}); !errors.Is(err, agentsvc.ErrLanding) {
		t.Errorf("a start in the repository while it lands: %v", err)
	}
	release()
	if _, ok := d.Land(sub); !ok {
		t.Error("still held after release")
	}
}
