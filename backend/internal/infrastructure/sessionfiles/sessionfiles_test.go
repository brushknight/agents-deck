package sessionfiles

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

const sid = "0b6c5e7a-1f2d-4c3b-9a8e-7d6c5b4a3f21"

func conversation(t *testing.T) (dir, transcript string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "projects")
	proj := filepath.Join(dir, "-work-shop")
	if err := os.MkdirAll(filepath.Join(proj, sid, "tool-results"), 0o700); err != nil {
		t.Fatal(err)
	}
	transcript = filepath.Join(proj, sid+".jsonl")
	_ = os.WriteFile(transcript, bytes.Repeat([]byte("line\n"), 200000), 0o600) // 1 MB: two parts
	_ = os.WriteFile(filepath.Join(proj, sid, "tool-results", "r1.txt"), []byte("ok"), 0o600)
	return dir, transcript
}

// A conversation lists and writes back whole, part by part, under the
// folder for the working folder here.
func TestRoundTrip(t *testing.T) {
	dir, transcript := conversation(t)
	files, err := Files{}.List(dir, transcript, sid)
	if err != nil || len(files) != 2 {
		t.Fatalf("%v %+v", err, files)
	}
	m := handover.Manifest{SessionID: sid, Files: files}
	to := filepath.Join(t.TempDir(), "projects")
	got, err := Write(to, "/elsewhere/shop", m, func(i int, off int64) ([]byte, error) {
		return Files{}.Read(dir, transcript, files[i], off)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(to, "-elsewhere-shop", sid+".jsonl") {
		t.Errorf("transcript at %s", got)
	}
	a, _ := os.ReadFile(transcript)
	b, _ := os.ReadFile(got)
	if !bytes.Equal(a, b) {
		t.Error("transcript differs")
	}
	if fi, err := os.Stat(got); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("transcript mode: %v %v", fi.Mode(), err)
	}
}

// A symbolic link in the conversation refuses it; so does a transcript
// outside the projects folder or one that is itself a link.
func TestSymlinksRefused(t *testing.T) {
	dir, transcript := conversation(t)
	outside := filepath.Join(t.TempDir(), "secret")
	_ = os.WriteFile(outside, []byte("x"), 0o600)
	if err := os.Symlink(outside, filepath.Join(filepath.Dir(transcript), sid, "tool-results", "leak")); err != nil {
		t.Fatal(err)
	}
	if _, err := (Files{}).List(dir, transcript, sid); err == nil {
		t.Error("a symbolic link out of the conversation passed")
	}
	if _, err := (Files{}).List(dir, outside, sid); err == nil {
		t.Error("a transcript outside the projects folder passed")
	}
	dir2, transcript2 := conversation(t)
	_ = os.Remove(transcript2)
	_ = os.Symlink(outside, transcript2)
	if _, err := (Files{}).List(dir2, transcript2, sid); err == nil {
		t.Error("a transcript that is a link passed")
	}
}

// What another machine sends is checked as it lands: more or other bytes
// than listed refuse it, and what was written is taken out again; a
// project folder here that is a link refuses it.
func TestWriteChecks(t *testing.T) {
	dir, transcript := conversation(t)
	files, _ := Files{}.List(dir, transcript, sid)
	m := handover.Manifest{SessionID: sid, Files: files}
	to := filepath.Join(t.TempDir(), "projects")
	_, err := Write(to, "/elsewhere/shop", m, func(i int, off int64) ([]byte, error) {
		b, err := Files{}.Read(dir, transcript, files[i], off)
		if i == 0 && len(b) > 0 {
			b[0] ^= 1
		}
		return b, err
	})
	if err == nil {
		t.Fatal("a file with the wrong bytes passed")
	}
	if _, err := os.Stat(filepath.Join(to, "-elsewhere-shop", sid+".jsonl")); err == nil {
		t.Error("the bad transcript was left")
	}
	to2 := filepath.Join(t.TempDir(), "projects")
	_ = os.MkdirAll(to2, 0o700)
	away := t.TempDir()
	_ = os.Symlink(away, filepath.Join(to2, "-elsewhere-shop"))
	_, err = Write(to2, "/elsewhere/shop", m, func(i int, off int64) ([]byte, error) { return Files{}.Read(dir, transcript, files[i], off) })
	if err == nil {
		t.Error("a project folder that is a link passed")
	}
	if ents, _ := os.ReadDir(away); len(ents) != 0 {
		t.Errorf("wrote through the link: %v", ents)
	}
}
