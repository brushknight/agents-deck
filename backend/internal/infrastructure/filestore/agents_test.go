package filestore_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository/repositorytest"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

func TestAgentFileContract(t *testing.T) {
	repositorytest.RunAgents(t, func(t *testing.T) repository.AgentRepository {
		return filestore.AgentFile{Path: filepath.Join(t.TempDir(), "agents.json")}
	})
}

// A file that doesn't parse is an error, and it is set aside, so the next
// save can't take what was in it for nothing.
func TestAgentFileBroken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agents.json")
	if err := os.WriteFile(path, []byte(`[{"agent": {"id": "k3f9a2"`), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, err := filestore.AgentFile{Path: path}.Load()
	var bad *filestore.BadError
	if !errors.As(err, &bad) || recs != nil {
		t.Fatalf("load: %v, %d records", err, len(recs))
	}
	names, _ := filepath.Glob(filepath.Join(dir, "agents.json.bad-*"))
	if len(names) != 1 {
		t.Fatalf("set aside as %v", names)
	}
	if b, _ := os.ReadFile(names[0]); !strings.Contains(string(b), "k3f9a2") {
		t.Errorf("set aside: %q", b)
	}
}
