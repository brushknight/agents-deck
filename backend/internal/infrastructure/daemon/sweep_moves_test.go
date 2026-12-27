package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// After a crash in the middle of a move, SweepMoves at start takes the
// files still arriving out of every account's projects folder, not only
// the default one's, and leaves the conversations alone.
func TestSweepMovesAfterACrash(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home")) // no real ~/.claude, even by mistake
	t.Setenv("AGENTSTERM_HOME", filepath.Join(root, "data"))
	work, play := filepath.Join(root, "claude-work"), filepath.Join(root, "claude-play")
	os.MkdirAll(filepath.Join(root, "data"), 0o700)
	cfg, _ := json.Marshal(map[string]any{"accounts": []map[string]string{
		{"name": "work", "dir": work, "color": "ink"},
		{"name": "play", "dir": play, "color": "sky"},
	}})
	if err := os.WriteFile(filepath.Join(root, "data", "config.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	const session = "0f6c1e2a-1111-2222-3333-444455556666"
	old := time.Now().Add(-time.Hour)
	var staged, kept []string
	for _, acc := range []string{work, play} {
		proj := filepath.Join(acc, "projects", "-w-shop")
		stage := filepath.Join(proj, ".handover-tmp-"+session+"-x1")
		if err := os.MkdirAll(stage, 0o700); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(stage, session+".jsonl"), []byte("half"), 0o600)
		os.Chtimes(stage, old, old)
		transcript := filepath.Join(proj, "other.jsonl")
		os.WriteFile(transcript, []byte("{}\n"), 0o600)
		staged, kept = append(staged, stage), append(kept, transcript)
	}
	(&Daemon{}).SweepMoves()
	for _, p := range staged {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("a conversation went: %v", err)
		}
	}
}
