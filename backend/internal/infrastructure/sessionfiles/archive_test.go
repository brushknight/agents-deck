package sessionfiles

// The archive a conversation travels in: packed whole, and a hostile one
// refused before anything is placed.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// tarEntry is one entry of a made-up archive.
type tarEntry struct {
	name string
	body []byte
	typ  byte  // tar.TypeReg when 0
	size int64 // the header's size when not 0 (else len(body))
	link string
}

// makeArchive writes a tar.gz of entries and gives its path and the
// manifest's Archive for it.
func makeArchive(t *testing.T, entries []tarEntry) (string, handover.Archive) {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	tw := tar.NewWriter(z)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o600, Size: int64(len(e.body)), Typeflag: tar.TypeReg, Linkname: e.link}
		if e.typ != 0 {
			h.Typeflag = e.typ
		}
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
		}
		if e.size != 0 {
			h.Size = e.size
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write(e.body) // short bodies are the point of some tests
		}
	}
	_ = tw.Flush()
	_ = z.Close()
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p, handover.Archive{Size: int64(buf.Len()), SHA256: sha256Hex(buf.Bytes())}
}

// listEntry is the file list entry for files.
func listEntry(files ...handover.File) tarEntry {
	b, _ := json.Marshal(files)
	return tarEntry{name: handover.ListName, body: b}
}

func fileOf(p string, body []byte) handover.File {
	return handover.File{Path: p, Size: int64(len(body)), SHA256: sha256Hex(body)}
}

// fetchFrom reads the archive at path as the other machine sends it.
func fetchFrom(path string) func(int64) ([]byte, error) {
	return func(off int64) ([]byte, error) { return ReadArchive(path, off, 0) }
}

// The conversation packs whole: its files, each hashed, then the list;
// its size and estimate say so before.
func TestPackAndSize(t *testing.T) {
	dir, transcript := conversation(t)
	s, err := Locate(dir, transcript, sid)
	if err != nil {
		t.Fatal(err)
	}
	files, size, estimate, err := s.Size(sid)
	if err != nil || files != 2 || size != 1_000_002 {
		t.Fatalf("size: %d %d %v", files, size, err)
	}
	if estimate <= 0 || estimate >= size/5 {
		t.Errorf("estimate %d for %d repeated bytes", estimate, size)
	}
	into := t.TempDir()
	path, pk, err := s.Pack(context.Background(), sid, into)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != into || pk.Files != 2 || pk.Bytes != size || pk.Archive.Size >= size/5 {
		t.Errorf("packed %s %+v", path, pk)
	}
	raw, _ := os.ReadFile(path)
	if sha256Hex(raw) != pk.Archive.SHA256 || int64(len(raw)) != pk.Archive.Size {
		t.Error("the archive isn't what Pack said")
	}
	z, _ := gzip.NewReader(bytes.NewReader(raw))
	tr := tar.NewReader(z)
	var names []string
	for h, err := tr.Next(); err == nil; h, err = tr.Next() {
		names = append(names, h.Name)
	}
	if strings.Join(names, ",") != sid+".jsonl,"+sid+"/tool-results/r1.txt,"+handover.ListName {
		t.Errorf("entries %v", names)
	}
}

// Packing stops when asked, and leaves nothing.
func TestPackStops(t *testing.T) {
	dir, transcript := conversation(t)
	s, _ := Locate(dir, transcript, sid)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	into := t.TempDir()
	if _, _, err := s.Pack(ctx, sid, into); err == nil {
		t.Fatal("packed after it was stopped")
	}
	if ents, _ := os.ReadDir(into); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
}

// Archives a deck left behind go; nothing else there does.
func TestSweepArchives(t *testing.T) {
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "handover-123.tar.gz"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(d, "keep.txt"), []byte("x"), 0o600)
	SweepArchives(d)
	if _, err := os.Stat(filepath.Join(d, "handover-123.tar.gz")); err == nil {
		t.Error("the archive stayed")
	}
	if _, err := os.Stat(filepath.Join(d, "keep.txt")); err != nil {
		t.Error("another file went")
	}
}

// Free measures the folder, or the nearest one above it that exists.
func TestFree(t *testing.T) {
	if n, err := Free(filepath.Join(t.TempDir(), "not", "made")); err != nil || n <= 0 {
		t.Errorf("%d %v", n, err)
	}
}

// A hostile archive, with a hash that matches what the manifest says, is
// refused while it unpacks: nothing is placed and the staging folder goes.
func TestHostileArchives(t *testing.T) {
	tr := []byte("{\"type\":\"user\"}\n")
	side := []byte("subagent\n")
	tn, sn := sid+".jsonl", sid+"/subagents/a.jsonl"
	good := []tarEntry{{name: tn, body: tr}, {name: sn, body: side}, listEntry(fileOf("", tr), fileOf(sn, side))}
	bytesOf := int64(len(tr) + len(side))
	cases := map[string]struct {
		entries []tarEntry
		files   int
		bytes   int64
		want    string
	}{
		"a symbolic link": {[]tarEntry{{name: tn, body: tr}, {name: sid + "/leak", typ: tar.TypeSymlink, link: "/etc/passwd"},
			listEntry(fileOf("", tr))}, 2, bytesOf, "isn't a regular file"},
		"a hard link": {[]tarEntry{{name: tn, body: tr}, {name: sid + "/leak", typ: tar.TypeLink, link: tn},
			listEntry(fileOf("", tr))}, 2, bytesOf, "isn't a regular file"},
		"a device": {[]tarEntry{{name: tn, body: tr}, {name: sid + "/dev", typ: tar.TypeChar}}, 2, bytesOf, "isn't a regular file"},
		"a folder": {[]tarEntry{{name: sid + "/", typ: tar.TypeDir}, {name: tn, body: tr}}, 2, bytesOf, "isn't a regular file"},
		"dotdot": {[]tarEntry{{name: tn, body: tr}, {name: sid + "/../../.credentials.json", body: side}},
			2, bytesOf, "outside the session's folder"},
		"absolute":      {[]tarEntry{{name: "/etc/cron.d/x", body: side}}, 2, bytesOf, "outside the session's folder"},
		"other session": {[]tarEntry{{name: "other-session-1234/x", body: side}}, 2, bytesOf, "outside the session's folder"},
		"too many files": {[]tarEntry{{name: tn, body: tr}, {name: sn, body: side}, {name: sid + "/b", body: nil}},
			2, bytesOf, "holds more than it said"},
		"a size bomb": {[]tarEntry{{name: tn, body: tr}, {name: sn, body: bytes.Repeat([]byte{0}, 1<<20)}},
			2, bytesOf, "holds more than it said"},
		"a header bigger than its body": {[]tarEntry{{name: tn, body: tr, size: 1 << 40}}, 2, bytesOf, "holds more than it said"},
		"a short body":                  {[]tarEntry{{name: tn, body: tr[:3], size: int64(len(tr))}}, 2, bytesOf, "didn't unpack"},
		"a wrong sha": {[]tarEntry{{name: tn, body: tr}, {name: sn, body: []byte("subagenT\n")}, listEntry(fileOf("", tr), fileOf(sn, side))},
			2, bytesOf, "hash differs"},
		"a file twice": {[]tarEntry{{name: tn, body: tr}, {name: tn, body: tr}}, 3, bytesOf + int64(len(tr)), "twice"},
		"no list":      {[]tarEntry{{name: tn, body: tr}, {name: sn, body: side}}, 2, bytesOf, "no file list"},
		"a file the list doesn't name": {[]tarEntry{{name: tn, body: tr}, {name: sn, body: side}, listEntry(fileOf("", tr), fileOf(sid+"/x", side))},
			2, bytesOf, "hash differs"},
		"a list that names more": {[]tarEntry{{name: tn, body: tr}, listEntry(fileOf("", tr), fileOf(sn, side))},
			2, bytesOf, "missing files"},
		"a list too long": {[]tarEntry{{name: tn, body: tr}, {name: handover.ListName, size: handover.MaxList + 1}}, 1, int64(len(tr)), "too long"},
		"not gzip":        {nil, 2, bytesOf, "isn't a tar.gz"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path, a := makeArchive(t, c.entries)
			if c.entries == nil {
				_ = os.WriteFile(path, []byte("plain text, not an archive"), 0o600)
				raw, _ := os.ReadFile(path)
				a = handover.Archive{Size: int64(len(raw)), SHA256: sha256Hex(raw)}
			}
			to := filepath.Join(t.TempDir(), "projects")
			m := handover.Manifest{SessionID: sid, Files: c.files, Bytes: c.bytes, Archive: a}
			_, err := Write(to, "/elsewhere/shop", m, fetchFrom(path))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("said %v, want %q", err, c.want)
			}
			ents, _ := os.ReadDir(filepath.Join(to, "-elsewhere-shop"))
			if len(ents) != 0 {
				t.Errorf("left %v", ents)
			}
		})
	}
	// The same files, as they should be, arrive.
	path, a := makeArchive(t, good)
	to := filepath.Join(t.TempDir(), "projects")
	got, err := Write(to, "/elsewhere/shop", handover.Manifest{SessionID: sid, Files: 2, Bytes: bytesOf, Archive: a}, fetchFrom(path))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(got), sid, "subagents", "a.jsonl")); !bytes.Equal(b, side) {
		t.Errorf("side file: %q", b)
	}
}

// An archive whose bytes differ from the hash the manifest names is
// refused before it is unpacked.
func TestArchiveHashChecked(t *testing.T) {
	tr := []byte("line\n")
	path, a := makeArchive(t, []tarEntry{{name: sid + ".jsonl", body: tr}, listEntry(fileOf("", tr))})
	a.SHA256 = strings.Repeat("0", 64)
	to := filepath.Join(t.TempDir(), "projects")
	_, err := Write(to, "/elsewhere/shop", handover.Manifest{SessionID: sid, Files: 1, Bytes: int64(len(tr)), Archive: a}, fetchFrom(path))
	if err == nil || !strings.Contains(err.Error(), "hash differs") {
		t.Fatalf("said %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(to, "-elsewhere-shop")); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
}
