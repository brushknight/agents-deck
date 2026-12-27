package resultsfs

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// craftIndex writes a v2 index with one entry per name, all naming blob.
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
		pad := 8 - (len(b)-start)%8
		b = append(b, make([]byte, pad)...)
	}
	h := sha1.Sum(b)
	b = append(b, h[:]...)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// R3: an index entry with ".." in its path makes git read a file outside
// the agent's folder (and outside the work tree) into the diff.
func TestIndexDotDot(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, "outside.txt"), "TOPSECRET_OUTSIDE\n")
	top := filepath.Join(base, "repo")
	if err := os.MkdirAll(top, 0o755); err != nil {
		t.Fatal(err)
	}
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "web", "a.txt"), "one\n")
	rcgit(t, top, "add", ".")
	rcgit(t, top, "commit", "-q", "-m", "first")
	blob := rcgit(t, top, "rev-parse", "HEAD:web/a.txt")
	craftIndex(t, filepath.Join(top, ".git", "index"), blob, "web/../../outside.txt", "web/a.txt")
	var r Reader
	r.Home = t.TempDir()
	for _, dir := range []string{filepath.Join(top, "web"), top} {
		d, err := r.Diff(context.Background(), dir)
		t.Logf("diff in %s: err %v\n%s", filepath.Base(dir), err, d.Text)
		if strings.Contains(d.Text, "TOPSECRET_OUTSIDE") {
			t.Errorf("diff in %s holds a file outside the folder", filepath.Base(dir))
		}
		s, err := r.Summary(context.Background(), dir)
		t.Logf("summary: %v %+v", err, s.Changed)
	}
}

// R3b: the same through a commit whose tree has a ".." entry (HEAD), with a
// clean index.
func TestTreeDotDot(t *testing.T) {
	base := t.TempDir()
	write(t, filepath.Join(base, "outside.txt"), "TOPSECRET_OUTSIDE\n")
	top := filepath.Join(base, "repo")
	_ = os.MkdirAll(top, 0o755)
	rcgit(t, top, "init", "-q", "-b", "main")
	write(t, filepath.Join(top, "a.txt"), "x\n")
	blob := rcgit(t, top, "hash-object", "-w", "a.txt")
	raw, _ := hex.DecodeString(blob)
	// tree "inner": outside.txt -> blob (different content so a diff shows)
	inner := append([]byte("100644 outside.txt\x00"), raw...)
	innerID := hashObj(t, top, "tree", inner)
	rawInner, _ := hex.DecodeString(innerID)
	dotdot := append([]byte("40000 ..\x00"), rawInner...)
	ddID := hashObj(t, top, "tree", dotdot)
	rawDD, _ := hex.DecodeString(ddID)
	rootT := append([]byte("40000 ..\x00"), rawDD...)
	rootID := hashObj(t, top, "tree", rootT)
	commit := rcgit(t, top, "commit-tree", rootID, "-m", "c")
	rcgit(t, top, "update-ref", "refs/heads/main", commit)
	_ = os.Remove(filepath.Join(top, ".git", "index"))
	var r Reader
	r.Home = t.TempDir()
	d, err := r.Diff(context.Background(), top)
	t.Logf("err %v\n%s", err, d.Text)
	if strings.Contains(d.Text, "TOPSECRET_OUTSIDE") {
		t.Errorf("diff holds a file outside the folder through a tree")
	}
}

func hashObj(t *testing.T, dir, typ string, body []byte) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "o")
	_ = os.WriteFile(f, body, 0o644)
	return rcgit(t, dir, "hash-object", "-w", "--literally", "-t", typ, f)
}

func TestSafePath(t *testing.T) {
	for p, ok := range map[string]bool{"web/a.txt": true, "a": true, ".gitignore": true, "x/.github/w.yml": true,
		"": false, "/etc/passwd": false, "web/../x": false, "./a": false, "a//b": false, "a/.": false,
		".git/config": false, "x/.GIT/config": false, ".git./x": false, "git~1/x": false, ".g‌it/x": false,
		"a\\b": runtime.GOOS != "windows", "a\x00b": false, "C:x": false} { // a backslash divides a path on Windows only
		if safePath(p) != ok {
			t.Errorf("safePath(%q) = %v, want %v", p, !ok, ok)
		}
	}
}
