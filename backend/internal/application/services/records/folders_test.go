package records_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
)

// A folder is written in full by the machine it is on, on every way in (a
// project made or changed here); a ~ folder another machine wrote is its
// own home's, never expanded here, and not this machine's problem, until
// that machine writes it in full itself.
func TestHomeFoldersAreTheirMachines(t *testing.T) {
	studio, attic := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	studio.projects.Home = "/home/studio"
	studio.book = projectsvc.NewBook(studio.projects, homeDirs{"/home/studio"}, nil) // the API's ~/ check
	attic.projects.Home = ""                                                         // an earlier build: kept as written

	// Made here with ~/: kept in full, and the same folder given again
	// with ~/ and a trailing slash is no change.
	if _, err := studio.book.Add(project.Project{Name: "shop", Folders: []string{"~/dev/shop/"}}); err != nil {
		t.Fatal(err)
	}
	if fs, _ := studio.f.Members("project", studio.projects.List()[0].ID+"/folders"); !slices.Equal(fs, []string{"studio:/home/studio/dev/shop"}) {
		t.Fatalf("shop on the feed: %q", fs)
	}
	if _, err := studio.book.Edit("shop", func(p *project.Project) error {
		p.Folders = []string{"~/dev/shop", "~/dev/shop-api"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if l := studio.projects.List(); !slices.Equal(l[0].Folders, []string{"/home/studio/dev/shop", "/home/studio/dev/shop-api"}) {
		t.Fatalf("shop after an edit with ~/: %q", l[0].Folders)
	}

	// attic's ~ folder, written by its earlier build.
	must(t, attic.f.Do(feed.PutOp("project", "pattic01/name", "attic"), feed.PutOp("project", "pattic01/made", 1),
		feed.AddOp("project", "pattic01/folders", "attic:~/dev/attic")))
	sync2(t, studio, attic)
	if n, err := studio.projects.RepairFolders(); n != 0 || err != nil {
		t.Fatalf("studio rewrote attic's folder: %d %v", n, err)
	}
	q := find(t, studio, "attic")
	if len(q.Elsewhere) != 1 || q.Elsewhere[0].Folder != "~/dev/attic" {
		t.Fatalf("attic's folder at studio: %+v", q.Elsewhere)
	}
	if p := studio.projects.Unusable(); p != "" {
		t.Errorf("attic's folder is studio's problem: %s", p)
	}
	if p := attic.projects.Unusable(); !strings.Contains(p, "attic: ~/dev/attic isn't a full path") {
		t.Errorf("attic's own problem: %q", p)
	}

	// attic's fixed build repairs its own; studio sees it in full.
	attic.projects.Home = "/home/attic"
	if n, err := attic.projects.RepairFolders(); n != 1 || err != nil {
		t.Fatalf("attic's repair: %d %v", n, err)
	}
	sync2(t, studio, attic)
	q = find(t, studio, "attic")
	if len(q.Elsewhere) != 1 || q.Elsewhere[0].Folder != "/home/attic/dev/attic" {
		t.Fatalf("attic's folder at studio after its repair: %+v", q.Elsewhere)
	}
	if l := find(t, attic, "attic"); !slices.Equal(l.Folders, []string{"/home/attic/dev/attic"}) {
		t.Fatalf("attic's own list: %+v", l)
	}
}

// homeDirs is dirs with ~/ as home.
type homeDirs struct{ home string }

func (h homeDirs) Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join(h.home, p[1:])
	}
	return p
}
func (homeDirs) IsDir(p string) bool         { return filepath.IsAbs(p) }
func (homeDirs) HasAccount(name string) bool { return true }
