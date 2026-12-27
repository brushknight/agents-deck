package gitwork

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// craftIndex writes a v2 index with one entry per name, all naming blob
// (as resultsfs's test does: git itself won't write such names).
func craftIndex(t *testing.T, path, blob string, names ...string) {
	t.Helper()
	var b []byte
	b = append(b, "DIRC"...)
	b = binary.BigEndian.AppendUint32(b, 2)
	b = binary.BigEndian.AppendUint32(b, uint32(len(names)))
	sum, _ := hex.DecodeString(blob)
	for _, n := range names {
		start := len(b)
		for i := 0; i < 6; i++ {
			b = binary.BigEndian.AppendUint32(b, 0)
		}
		b = binary.BigEndian.AppendUint32(b, 0o100644)
		b = binary.BigEndian.AppendUint32(b, 0)
		b = binary.BigEndian.AppendUint32(b, 0)
		b = binary.BigEndian.AppendUint32(b, 1)
		b = append(b, sum...)
		b = binary.BigEndian.AppendUint16(b, uint16(len(n)))
		b = append(b, n...)
		b = append(b, make([]byte, 8-(len(b)-start)%8)...)
	}
	h := sha1.Sum(b)
	b = append(b, h[:]...)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// An index entry outside the work tree, or in its .git folder, stops State
// and Sync before git reads or writes anything by it, as it does for the
// results reader.
func TestIndexPathsOutsideRefused(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	for _, bad := range []string{"web/../../outside.txt", ".GIT/config", "web/.git/hooks/x", "/etc/hosts"} {
		t.Run(bad, func(t *testing.T) {
			ctx := context.Background()
			top := filepath.Join(t.TempDir(), "repo")
			git(t, filepath.Dir(top), "init", "--quiet", "-b", "main", top)
			commit(t, top, "a.txt")
			blob := git(t, top, "rev-parse", "HEAD:a.txt")
			craftIndex(t, filepath.Join(top, ".git", "index"), blob, bad, "a.txt")
			if _, err := State(ctx, top); !errors.Is(err, errPathOutside) {
				t.Errorf("State: %v", err)
			}
			if s := Sync(ctx, top, handover.Work{Commit: blob, Branch: "main"}, "attic"); !strings.Contains(s, errPathOutside.Error()) {
				t.Errorf("Sync: %s", s)
			}
		})
	}
	// A good index still reads.
	top := filepath.Join(t.TempDir(), "repo")
	git(t, filepath.Dir(top), "init", "--quiet", "-b", "main", top)
	commit(t, top, "a.txt")
	if _, err := State(context.Background(), top); err != nil {
		t.Errorf("a good index: %v", err)
	}
}

// An index that gets a bad entry after the sync checked it (an agent or a
// hand-run git in the folder) is checked again before read-tree writes
// files by it.
func TestIndexCheckedAgainBeforeReadTree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	ctx := context.Background()
	top := filepath.Join(t.TempDir(), "repo")
	git(t, filepath.Dir(top), "init", "--quiet", "-b", "main", top)
	commit(t, top, "a.txt")
	head := git(t, top, "rev-parse", "HEAD")
	blob := git(t, top, "rev-parse", "HEAD:a.txt")
	s, _, err := newSyncer(ctx, top)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	craftIndex(t, filepath.Join(top, ".git", "index"), blob, "web/../../outside.txt", "a.txt")
	if _, err := s.tree(ctx, head, "read-tree", "-m", "-u", head); !errors.Is(err, errPathOutside) {
		t.Errorf("read-tree after the index changed: %v", err)
	}
}
