package teams

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// garden is a small team file: boss at the top, a garden team of three, and
// a researcher who reports to boss by hand.
func garden() File {
	return File{Version: 1, Root: "boss01",
		Teams:     []Team{{Name: "Garden app", Project: "garden-app", Lead: "lead01", Members: []string{"eng001", "des001"}}},
		ReportsTo: map[string]string{"res001": "boss01"}}
}

func TestCheck(t *testing.T) {
	if err := garden().Check(); err != nil {
		t.Fatalf("a good file: %v", err)
	}
	for _, c := range []struct {
		name string
		edit func(f *File)
		want string
	}{
		{"version", func(f *File) { f.Version = 2 }, "version"},
		{"bad id", func(f *File) { f.Teams[0].Members = append(f.Teams[0].Members, "Not An Id") }, "isn't an agent id"},
		{"bad root", func(f *File) { f.Root = "../x" }, "isn't an agent id"},
		{"no name", func(f *File) { f.Teams[0].Name = "" }, "no name"},
		{"two teams one name", func(f *File) { f.Teams = append(f.Teams, Team{Name: "Garden app", Lead: "lead02"}) }, "two teams"},
		{"lead is a member", func(f *File) { f.Teams[0].Members = append(f.Teams[0].Members, "lead01") }, "its lead and a member"},
		{"root reports", func(f *File) { f.ReportsTo["boss01"] = "res001" }, "can't report"},
		{"root is a member", func(f *File) { f.Teams[0].Members = append(f.Teams[0].Members, "boss01") }, "can't report"},
		{"two parents, two teams", func(f *File) {
			f.Teams = append(f.Teams, Team{Name: "Docs", Project: "docs", Lead: "lead02", Members: []string{"eng001"}})
		}, "two parents"},
		{"two parents, team and reportsTo", func(f *File) { f.ReportsTo["eng001"] = "res001" }, "two parents"},
		{"loop", func(f *File) {
			f.Root = ""
			f.ReportsTo = map[string]string{"aaa001": "bbb001", "bbb001": "ccc001", "ccc001": "aaa001"}
		}, "loop"},
		{"loop through a team", func(f *File) { f.ReportsTo["lead01"] = "eng001" }, "loop"},
		{"self", func(f *File) { f.ReportsTo["res001"] = "res001" }, "loop"},
	} {
		f := garden()
		c.edit(&f)
		err := f.Check()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.want)
		}
	}
	// The same parent twice (a team and reportsTo agreeing) is one parent.
	f := garden()
	f.ReportsTo["eng001"] = "lead01"
	if err := f.Check(); err != nil {
		t.Errorf("a team and reportsTo agreeing: %v", err)
	}
}

func TestParents(t *testing.T) {
	got, err := garden().Parents()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"eng001": "lead01", "des001": "lead01", "lead01": "boss01", "res001": "boss01"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parents: %v, want %v", got, want)
	}
	// reportsTo moves a lead away from the root.
	f := garden()
	f.ReportsTo["lead01"] = "res001"
	if got, _ := f.Parents(); got["lead01"] != "res001" {
		t.Errorf("a lead with reportsTo: parent %q", got["lead01"])
	}
	// No root: leads have no parent.
	f = garden()
	f.Root, f.ReportsTo = "", nil
	if got, _ := f.Parents(); got["lead01"] != "" {
		t.Errorf("no root: lead's parent %q", got["lead01"])
	}
}

func TestBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "teams.json")
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Get(); got.Version != 1 || len(got.Teams) != 0 || got.ReportsTo == nil {
		t.Errorf("a missing file is an empty one: %+v", got)
	}
	ch, stop := b.Subscribe()
	defer stop()
	bad := garden()
	bad.ReportsTo["lead01"] = "eng001"
	if err := b.Set(bad); err == nil {
		t.Fatal("a loop was saved")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a refused file was written: %v", err)
	}
	if err := b.Set(garden()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Error("a subscriber wasn't told about the change")
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	// It reads back the same; changing what Get returned changes nothing.
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Get()
	if !reflect.DeepEqual(got, garden()) {
		t.Errorf("read back %+v", got)
	}
	got.Teams[0].Members[0] = "zzz999"
	if again.Get().Teams[0].Members[0] != "eng001" {
		t.Error("Get shares its lists with the book")
	}
	// A file broken by hand: an error, and the book starts empty.
	if err := os.WriteFile(path, []byte(`{"version": 1, "reportsTo": {"a1": "a1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := Open(path); err == nil || len(b.Get().ReportsTo) != 0 {
		t.Errorf("a file with a loop: %v, %+v", err, b.Get())
	}
}
