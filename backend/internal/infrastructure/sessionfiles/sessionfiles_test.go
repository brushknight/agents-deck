package sessionfiles

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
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
	_ = os.WriteFile(transcript, bytes.Repeat([]byte("line\n"), 200000), 0o600) // 1 MB
	_ = os.WriteFile(filepath.Join(proj, sid, "tool-results", "r1.txt"), []byte("ok"), 0o600)
	return dir, transcript
}

// packed packs the conversation and gives the manifest another machine
// gets, and the fetch of its archive.
func packed(t *testing.T, dir, transcript string) (handover.Manifest, func(int64) ([]byte, error)) {
	t.Helper()
	path, pk, err := Files{}.Pack(context.Background(), dir, transcript, sid, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return handover.Manifest{SessionID: sid, Files: pk.Files, Bytes: pk.Bytes, Archive: pk.Archive}, fetchFrom(path)
}

// A conversation packs, travels part by part and unpacks whole, under
// the folder for the working folder here.
func TestRoundTrip(t *testing.T) {
	dir, transcript := conversation(t)
	m, fetch := packed(t, dir, transcript)
	parts := 0
	to := filepath.Join(t.TempDir(), "projects")
	got, err := Write(to, "/elsewhere/shop", m, func(off int64) ([]byte, error) { parts++; return fetch(off) })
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
	if r, _ := os.ReadFile(filepath.Join(to, "-elsewhere-shop", sid, "tool-results", "r1.txt")); string(r) != "ok" {
		t.Errorf("side file %q", r)
	}
	if fi, err := os.Stat(got); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("transcript mode: %v %v", fi.Mode(), err)
	}
	if ents, _ := os.ReadDir(filepath.Join(to, "-elsewhere-shop")); len(ents) != 2 {
		t.Errorf("more than the conversation was left: %v", ents)
	}
	if parts < 1 || m.Archive.Size > 64<<10 {
		t.Errorf("%d parts for an archive of %d bytes (1 MB of lines packs small)", parts, m.Archive.Size)
	}
}

// A conversation bigger than one part travels in several.
func TestRoundTripInParts(t *testing.T) {
	dir, transcript := conversation(t)
	noise := make([]byte, 3*handover.Chunk/2)
	_, _ = rand.Read(noise) // doesn't pack
	_ = os.WriteFile(filepath.Join(filepath.Dir(transcript), sid, "tool-results", "noise.bin"), noise, 0o600)
	m, fetch := packed(t, dir, transcript)
	parts := 0
	to := filepath.Join(t.TempDir(), "projects")
	if _, err := Write(to, "/elsewhere/shop", m, func(off int64) ([]byte, error) { parts++; return fetch(off) }); err != nil {
		t.Fatal(err)
	}
	if parts < 2 {
		t.Errorf("%d parts", parts)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "-elsewhere-shop", sid, "tool-results", "noise.bin")); !bytes.Equal(b, noise) {
		t.Error("noise differs")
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
	if _, _, _, err := (Files{}).Size(dir, transcript, sid); err == nil {
		t.Error("a symbolic link out of the conversation passed Size")
	}
	into := t.TempDir()
	if _, _, err := (Files{}).Pack(context.Background(), dir, transcript, sid, into); err == nil {
		t.Error("a symbolic link out of the conversation was packed")
	}
	if ents, _ := os.ReadDir(into); len(ents) != 0 {
		t.Errorf("a refused pack left %v", ents)
	}
	if _, _, _, err := (Files{}).Size(dir, outside, sid); err == nil {
		t.Error("a transcript outside the projects folder passed")
	}
	dir2, transcript2 := conversation(t)
	_ = os.Remove(transcript2)
	_ = os.Symlink(outside, transcript2)
	if _, _, err := (Files{}).Pack(context.Background(), dir2, transcript2, sid, t.TempDir()); err == nil {
		t.Error("a transcript that is a link passed")
	}
}

// What another machine sends is checked as it lands: other bytes than
// it said refuse it, and what was written is taken out again; a project
// folder here that is a link refuses it.
func TestWriteChecks(t *testing.T) {
	dir, transcript := conversation(t)
	m, fetch := packed(t, dir, transcript)
	to := filepath.Join(t.TempDir(), "projects")
	_, err := Write(to, "/elsewhere/shop", m, func(off int64) ([]byte, error) {
		b, err := fetch(off)
		if off == 0 && len(b) > 40 {
			b[40] ^= 1
		}
		return b, err
	})
	if err == nil {
		t.Fatal("an archive with the wrong bytes passed")
	}
	if _, err := os.Stat(filepath.Join(to, "-elsewhere-shop", sid+".jsonl")); err == nil {
		t.Error("the bad transcript was left")
	}
	to2 := filepath.Join(t.TempDir(), "projects")
	_ = os.MkdirAll(to2, 0o700)
	away := t.TempDir()
	_ = os.Symlink(away, filepath.Join(to2, "-elsewhere-shop"))
	if _, err = Write(to2, "/elsewhere/shop", m, fetch); err == nil {
		t.Error("a project folder that is a link passed")
	}
	if ents, _ := os.ReadDir(away); len(ents) != 0 {
		t.Errorf("wrote through the link: %v", ents)
	}
}

// A manifest over the caps is refused before anything is fetched.
func TestWriteRefusesOverTheCaps(t *testing.T) {
	for _, m := range []handover.Manifest{
		{SessionID: sid, Files: handover.MaxFiles + 1, Bytes: 1, Archive: handover.Archive{Size: 1, SHA256: sha256Hex(nil)}},
		{SessionID: sid, Files: 1, Bytes: handover.MaxBytes + 1, Archive: handover.Archive{Size: 1, SHA256: sha256Hex(nil)}},
		// Nothing to unpack, and an archive of 3 GB to fetch.
		{SessionID: sid, Files: 1, Bytes: 0, Archive: handover.Archive{Size: 3 << 30, SHA256: sha256Hex(nil)}},
	} {
		fetched := false
		_, err := Write(filepath.Join(t.TempDir(), "projects"), "/elsewhere/shop", m, func(int64) ([]byte, error) { fetched = true; return nil, nil })
		if err == nil || fetched {
			t.Errorf("%+v: %v, fetched %v", m, err, fetched)
		}
	}
}

// The archive takes disk beside the files it unpacks: a disk with room
// for the files but not for both is refused before anything is fetched.
func TestWriteCountsTheArchive(t *testing.T) {
	old := diskFree
	t.Cleanup(func() { diskFree = old })
	diskFree = func(string) (int64, error) { return handover.Spare + 3<<20, nil }
	m := handover.Manifest{SessionID: sid, Files: 1, Bytes: 2 << 20, Archive: handover.Archive{Size: 2 << 20, SHA256: sha256Hex(nil)}}
	fetched := false
	_, err := Write(filepath.Join(t.TempDir(), "projects"), "/elsewhere/shop", m, func(int64) ([]byte, error) { fetched = true; return nil, nil })
	if err == nil || fetched || !strings.Contains(err.Error(), "(4 MB for the conversation and its archive") {
		t.Errorf("%v, fetched %v", err, fetched)
	}
}
