package filestore

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// files lists the names in dir, sorted.
func files(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestWrite_ReplacesTheFileOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agents.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "new" {
		t.Errorf("file holds %q, want new", b)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != Mode {
			t.Errorf("mode %v, want %v", fi.Mode().Perm(), Mode)
		}
	}
	if got := files(t, dir); len(got) != 1 {
		t.Errorf("left behind: %v", got)
	}
}

func TestWriteJSON_Format(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.json")
	if err := WriteJSON(path, map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "{\n  \"a\": 1\n}\n" {
		t.Errorf("got %q", b)
	}
}

// A crash after the new bytes are written but before the rename: the old
// file is untouched and still reads.
func TestWrite_CrashBeforeRenameKeepsTheOldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "prompt-queue.json")
	if err := WriteJSON(path, []string{"first"}); err != nil {
		t.Fatal(err)
	}
	crash := errors.New("crash")
	rename = func(from, to string) error {
		// The new file is complete on disk at this point.
		if b, err := os.ReadFile(from); err != nil || !strings.Contains(string(b), "second") {
			t.Errorf("temporary file before the rename: %q, %v", b, err)
		}
		panic(crash)
	}
	defer func() { rename = os.Rename }()
	func() {
		defer func() {
			if r := recover(); r != crash {
				t.Fatalf("recovered %v", r)
			}
		}()
		_ = WriteJSON(path, []string{"second"})
	}()
	rename = os.Rename

	var got []string
	if err := ReadJSON(path, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "first" {
		t.Errorf("after the crash the file holds %v, want [first]", got)
	}
	// The next write still works beside the leftover temporary file.
	if err := WriteJSON(path, []string{"third"}); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(path, &got); err != nil || got[0] != "third" {
		t.Errorf("got %v, %v", got, err)
	}
}

// A rename that fails cleans its temporary file up and says so.
func TestWrite_FailedRenameLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devices.json")
	rename = func(string, string) error { return errors.New("disk full") }
	defer func() { rename = os.Rename }()
	if err := Write(path, []byte("x")); err == nil {
		t.Fatal("no error")
	}
	if got := files(t, dir); len(got) != 0 {
		t.Errorf("left behind: %v", got)
	}
}

// A file cut short is set aside, never read as empty, and a save after it
// can't overwrite what was in it.
func TestReadJSON_TruncatedFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agents.json")
	full := `[{"id":"a1","title":"made-up agent"},{"id":"a2"}]`
	cut := full[:len(full)/2]
	if err := os.WriteFile(path, []byte(cut), 0o644); err != nil {
		t.Fatal(err)
	}
	now = func() time.Time { return time.Unix(1700000000, 0) }
	defer func() { now = time.Now }()

	v := []map[string]string{{"keep": "me"}}
	err := ReadJSON(path, &v)
	var bad *BadError
	if !errors.As(err, &bad) {
		t.Fatalf("err = %v, want a *BadError", err)
	}
	if len(v) != 1 || v[0]["keep"] != "me" {
		t.Errorf("v changed to %v", v)
	}
	want := path + ".bad-1700000000"
	if bad.Aside != want {
		t.Errorf("aside %q, want %q", bad.Aside, want)
	}
	if !strings.Contains(err.Error(), "kept as agents.json.bad-1700000000") {
		t.Errorf("message %q", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the broken file is still at its name: %v", err)
	}
	b, _ := os.ReadFile(want)
	if string(b) != cut {
		t.Errorf("set-aside file holds %q", b)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(want); fi.Mode().Perm() != Mode {
			t.Errorf("set-aside mode %v", fi.Mode().Perm())
		}
	}

	// A second broken file in the same second gets a name of its own.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(path, &v); !errors.As(err, &bad) || bad.Aside != want+"-2" {
		t.Errorf("second set-aside: %v", err)
	}
}

func TestReadJSON_MissingAndGood(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pets.json")
	var v map[string]int
	if err := ReadJSON(path, &v); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSON(path, &v); err != nil || v["a"] != 1 {
		t.Errorf("got %v, %v", v, err)
	}
}

// Two writers at once: each write is whole, the last one wins, and no
// temporary file is left over.
func TestWrite_TwoWriters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "links.json")
	var wg sync.WaitGroup
	for w := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				body := fmt.Sprintf(`{"writer":%d,"n":%d,"pad":%q}`, w, i, strings.Repeat("x", 4096*(w+1)))
				if err := Write(path, []byte(body)); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	// A reader during the writes sees whole files only. (Not on Windows,
	// where an open file can't be replaced.)
	stop := make(chan struct{})
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for runtime.GOOS != "windows" {
			select {
			case <-stop:
				return
			default:
			}
			if b, err := os.ReadFile(path); err == nil && !strings.HasSuffix(string(b), `"}`) {
				t.Errorf("a reader saw part of a file: %d bytes", len(b))
				return
			}
		}
	}()
	wg.Wait()
	close(stop)
	<-readerDone
	var v struct{ Writer, N int }
	if err := ReadJSON(path, &v); err != nil {
		t.Fatal(err)
	}
	if v.N != 49 {
		t.Errorf("last write n=%d, want 49", v.N)
	}
	if got := files(t, dir); len(got) != 1 {
		t.Errorf("left behind: %v", got)
	}
}

func TestReadJSON_KeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-settings.json")
	if err := os.WriteFile(path, []byte(`{"b":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	v := struct{ A, B int }{A: 1}
	if err := ReadJSON(path, &v); err != nil || v.A != 1 || v.B != 2 {
		t.Errorf("got %+v, %v", v, err)
	}
	if err := os.WriteFile(path, []byte(`{"b":"two"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var bad *BadError
	if err := ReadJSON(path, &v); !errors.As(err, &bad) || v.B != 2 {
		t.Errorf("wrong shape: %+v, %v", v, err)
	}
}

// A file that is there but can't be read is set aside like a broken one, so
// the next save can't replace what the deck couldn't read.
func TestReadJSON_UnreadableFileIsSetAside(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "watched.json")
	if err := os.WriteFile(path, []byte(`["keep-1","keep-2"]`), 0o000); err != nil {
		t.Fatal(err)
	}
	var ids []string
	err := ReadJSON(path, &ids)
	var bad *BadError
	if !errors.As(err, &bad) || bad.Aside == "" || len(ids) != 0 {
		t.Fatalf("err = %v, ids %v", err, ids)
	}
	if err := WriteJSON(path, []string{"new"}); err != nil {
		t.Fatal(err)
	}
	os.Chmod(bad.Aside, 0o600)
	if b, _ := os.ReadFile(bad.Aside); string(b) != `["keep-1","keep-2"]` {
		t.Errorf("set-aside file holds %q", b)
	}
}

// A file holding null reads as no value, not as a broken file.
func TestReadJSON_Null(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-names.json")
	if err := os.WriteFile(path, []byte("null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := ReadJSON(path, &m); err != nil || m != nil {
		t.Errorf("got %v, %v", m, err)
	}
}

// WriteMode keeps the mode it is given; Rename moves a file over another
// and a folder to a new name.
func TestWriteModeAndRename(t *testing.T) {
	dir := t.TempDir()
	pub := filepath.Join(dir, "ca.pem")
	if err := WriteMode(pub, []byte("cert"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(pub); runtime.GOOS != "windows" && st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode())
	}
	part := filepath.Join(dir, "download.part")
	os.WriteFile(part, []byte("new"), 0o600)
	os.WriteFile(pub, []byte("old"), 0o600)
	if err := Rename(part, pub); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(pub); string(b) != "new" {
		t.Errorf("after the move: %q", b)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Errorf("the old name is still there: %v", err)
	}
	from, to := filepath.Join(dir, "inbox"), filepath.Join(dir, "chats", "inbox")
	os.MkdirAll(filepath.Join(from, "a"), 0o700)
	os.MkdirAll(filepath.Dir(to), 0o700)
	if err := Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(to, "a")); err != nil || !st.IsDir() {
		t.Errorf("folder not moved: %v", err)
	}
}

// Create makes a new file with its mode and never replaces one.
func TestCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "made-up", "ca.pem")
	if err := Create(path, []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Create(path, []byte("second"), 0o644); !errors.Is(err, os.ErrExist) {
		t.Fatalf("over an existing file: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "first" {
		t.Fatalf("replaced: %q", b)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", st.Mode())
	}
	if left, _ := filepath.Glob(path + ".new-*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// ReadJSONKeep leaves a file it can't read now where it is and says why;
// only bytes that don't parse are set aside. ReadJSON keeps its own rule
// (anything that doesn't read is set aside) for the callers that save
// after a read.
func TestReadJSONKeep_OnlyWhatDoesntParseIsSetAside(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file the test can't read")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "machines.json")
	if err := os.WriteFile(path, []byte(`{"studio":1}`), 0o000); err != nil {
		t.Fatal(err)
	}
	m := map[string]int{"default": 7}
	err := ReadJSONKeep(path, &m)
	var bad *BadError
	if err == nil || errors.As(err, &bad) || errors.Is(err, fs.ErrNotExist) || len(m) != 1 || m["default"] != 7 {
		t.Fatalf("unreadable: err %v, m %v", err, m)
	}
	if got := files(t, dir); len(got) != 1 || got[0] != "machines.json" {
		t.Fatalf("files after an unreadable read: %v", got)
	}
	os.Chmod(path, 0o600)
	if err := ReadJSONKeep(path, &m); err != nil || m["studio"] != 1 || m["default"] != 7 {
		t.Fatalf("readable again: err %v, m %v", err, m)
	}

	if err := os.WriteFile(path, []byte(`{"studio":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadJSONKeep(path, &m); !errors.As(err, &bad) || bad.Aside == "" {
		t.Fatalf("cut short: err %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a file that doesn't parse stays in place: %v", err)
	}
	if err := ReadJSONKeep(path, &m); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no file: %v", err)
	}
}

// Load names the three outcomes: read (or no file), set aside, not now.
func TestLoad_SaysWhatCameOfTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "members.json")
	var m map[string]int
	if o, err := Load(path, &m); o != Read || err != nil {
		t.Fatalf("no file: %v %v", o, err)
	}
	if err := os.WriteFile(path, []byte(`{"studio":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, err := Load(path, &m); o != Read || err != nil || m["studio"] != 1 {
		t.Fatalf("a good file: %v %v %v", o, err, m)
	}
	if err := os.WriteFile(path, []byte(`{"studio":`), 0o600); err != nil {
		t.Fatal(err)
	}
	var bad *BadError
	if o, err := Load(path, &m); o != SetAsideNow || !errors.As(err, &bad) {
		t.Fatalf("cut short: %v %v", o, err)
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return // needs a file the test can't read
	}
	if err := os.WriteFile(path, []byte(`{"studio":2}`), 0o000); err != nil {
		t.Fatal(err)
	}
	if o, err := Load(path, &m); o != NotNow || err == nil || m["studio"] != 1 {
		t.Fatalf("unreadable: %v %v %v", o, err, m)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("an unreadable file moved: %v", err)
	}
}
