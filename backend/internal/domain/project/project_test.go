package project

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// home is a machine whose home folder is /home/sam, where every full path
// is a folder and the only account is work.
type home struct{}

func (home) Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join("/home/sam", strings.TrimPrefix(p, "~"))
	}
	return p
}
func (home) IsDir(p string) bool         { return filepath.IsAbs(p) }
func (home) HasAccount(name string) bool { return name == "work" }

func TestCleanDir(t *testing.T) {
	for in, want := range map[string]string{
		"/work/shop/": "/work/shop", " ~/notes ": "/home/sam/notes", "~": "/home/sam", "/work/a/../b": "/work/b",
		"work/shop": "", "": "", "  ": "", "~sam/x": "",
	} {
		if got := CleanDir(in, home{}); got != want {
			t.Errorf("CleanDir(%q) = %q, want %q", in, got, want)
		}
	}
}

// Find matches a name without case, or an id exactly; the first wins.
func TestFind(t *testing.T) {
	list := []Project{{ID: "p1", Name: "Harbor"}, {ID: "", Name: "quay"}, {ID: "p3", Name: "p1"}}
	for name, want := range map[string]int{"harbor": 0, "HARBOR": 0, "p1": 0, "QUAY": 1, "p3": 2, "P3": -1, "": -1, "nope": -1} {
		if got := Find(list, name); got != want {
			t.Errorf("Find(%q) = %d, want %d", name, got, want)
		}
	}
}

// A folder belongs to one project: the same folder in other words (a
// slash, ~/) is the same; one inside another project's isn't; the project
// itself (by id) doesn't count.
func TestFolderOwnerAndFits(t *testing.T) {
	list := []Project{{ID: "p1", Name: "harbor", Folders: []string{"~/harbor", "/work/web"}}, {ID: "p2", Name: "quay", Folders: []string{"/work/quay"}}}
	for _, c := range []struct {
		self    string
		folders []string
		owner   int
		as      string
	}{
		{"", []string{"/home/sam/harbor/"}, 0, "~/harbor"},
		{"", []string{"/work/x", "/work/quay/."}, 1, "/work/quay"},
		{"", []string{"/home/sam/harbor/ios"}, -1, ""},
		{"p1", []string{"/work/web"}, -1, ""},
		{"p2", []string{"/work/web"}, 0, "/work/web"},
		{"", []string{"relative"}, -1, ""},
	} {
		if i, f := FolderOwner(list, c.self, c.folders, home{}); i != c.owner || f != c.as {
			t.Errorf("FolderOwner(%s, %v) = %d %q, want %d %q", c.self, c.folders, i, f, c.owner, c.as)
		}
	}
	for _, c := range []struct {
		self int
		p    Project
		msg  string
	}{
		{-1, Project{Name: "HARBOR", Folders: []string{"/work/new"}}, "there is a project called HARBOR already"},
		{-1, Project{Name: "p2", Folders: []string{"/work/new"}}, "there is a project called p2 already"},
		{-1, Project{Name: "new", Folders: []string{"/work/web/"}}, "/work/web is a folder of harbor already: a folder belongs to one project"},
		{0, Project{Name: "Harbor", Folders: []string{"~/harbor", "/work/web"}}, ""},
		{0, Project{Name: "Quay", Folders: []string{"~/harbor"}}, "there is a project called Quay already"},
		{1, Project{Name: "quay", Folders: []string{"/work/quay", "/work/web"}}, "/work/web is a folder of harbor already: a folder belongs to one project"},
	} {
		err := Fits(list, c.self, c.p, home{})
		got := ""
		if err != nil {
			got = err.Error()
			if e, ok := err.(*Error); !ok || e.Code != CodeClash {
				t.Errorf("%+v: not a clash: %#v", c.p, err)
			}
		}
		if got != c.msg {
			t.Errorf("Fits(%d, %+v) = %q, want %q", c.self, c.p, got, c.msg)
		}
	}
}

func TestWithPaths(t *testing.T) {
	got := WithPaths([]Project{{Folder: "~/a", Folders: []string{"~/a", "/b"}}, {}}, home{})
	want := []Project{{Folder: "~/a", Folders: []string{"~/a", "/b"}, Path: "/home/sam/a", Paths: []string{"/home/sam/a", "/b"}}, {Paths: []string{}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WithPaths: %+v", got)
	}
}

// Clean keeps the first folder as Folder, and only the first of the same
// folder in other words.
func TestClean(t *testing.T) {
	p, err := Clean(Project{Name: "\tharbor ", Folders: []string{"~/harbor", "/home/sam/harbor/", " /work/web "}, Hat: &Hat{}}, home{})
	if err != nil || p.Name != "harbor" || !reflect.DeepEqual(p.Folders, []string{"~/harbor", "/work/web"}) || p.Folder != "~/harbor" || p.Hat != nil {
		t.Errorf("clean: %+v %v", p, err)
	}
	if p, err := Clean(Project{Name: "old", Folder: " /work/old "}, home{}); err != nil || !reflect.DeepEqual(p.Folders, []string{"/work/old"}) || p.Folder != "/work/old" {
		t.Errorf("an older client's folder: %+v %v", p, err)
	}
	if _, err := Clean(Project{Name: "x", Folders: []string{"/w"}, Account: "work", Tool: "claude", Hat: &Hat{Shape: "none"}}, home{}); err != nil {
		t.Errorf("claude, an account and no hat: %v", err)
	}
}

func TestTags(t *testing.T) {
	got, err := CleanTags([]string{" iOS ", "web", "ios", "", "a.b_c-1"})
	if err != nil || !reflect.DeepEqual(got, []string{"ios", "web", "a.b_c-1"}) {
		t.Fatalf("CleanTags: %v %v", got, err)
	}
	for _, bad := range []string{"two words", "a/b", strings.Repeat("x", 33), "émoji"} {
		if _, err := CleanTags([]string{bad}); err == nil {
			t.Errorf("tag %q passed", bad)
		}
	}
	many := make([]string, MaxTags+1)
	for i := range many {
		many[i] = "t" + strings.Repeat("x", i)
	}
	if _, err := CleanTags(many); err == nil {
		t.Error("too many tags passed")
	}
}

// A project with folders on another machine only is fine here: it needs a
// folder somewhere. An alias finds it as its id does.
func TestFoldersElsewhereAndAliases(t *testing.T) {
	p, err := Clean(Project{Name: "shop", Elsewhere: []Folder{{Machine: "attic", Folder: "/srv/shop"}}}, home{})
	if err != nil || p.Folder != "" || len(p.Folders) != 0 {
		t.Fatalf("Clean: %+v %v", p, err)
	}
	if _, err := Clean(Project{Name: "shop"}, home{}); err == nil {
		t.Fatal("a project with no folder anywhere passed")
	}
	list := []Project{{ID: "p1", Name: "shop", Aliases: []string{"p9"}}, {ID: "p2", Name: "p9"}}
	if Find(list, "p9") != 1 || Find(list, "P9") != 1 {
		t.Fatal("a name beats an alias")
	}
	if Find([]Project{list[0]}, "p9") != 0 {
		t.Fatal("an alias doesn't find its project")
	}
}
