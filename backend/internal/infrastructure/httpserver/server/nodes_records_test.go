package server

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// anyDir is project.Machine for these tests: every full path is a folder.
type anyDir struct{}

func (anyDir) Expand(p string) string { return p }
func (anyDir) IsDir(p string) bool    { return filepath.IsAbs(p) }
func (anyDir) HasAccount(string) bool { return true }

// deckRecords is one deck's shared records, as serve wires them.
type deckRecords struct {
	book  *projectsvc.Book
	links *links.Book
	pos   *agentmap.Positions
}

func withRecords(t *testing.T, d *deck) deckRecords {
	t.Helper()
	f := withFeed(t, d)
	n := d.s.Node
	ids := records.MachineIDs{Me: n.Name, Tags: func() map[string]string {
		var names []string
		for _, x := range n.List() {
			names = append(names, x.Name)
		}
		return node.Tags(n.Name, names)
	}}
	p := records.NewProjects(f, n.Name, time.Now)
	lb, l, err := records.OpenLinks(f, ids)
	if err != nil {
		t.Fatal(err)
	}
	pb, pos, err := records.OpenPositions(f, ids, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := records.NewWatch(f, p, l, pos)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go w.Run(ctx)
	return deckRecords{book: projectsvc.NewBook(p, anyDir{}, nil), links: lb, pos: pb}
}

// Over the real link: a project made on studio shows on attic, which adds
// its own folder; a link, a tile and a rank set on one show on the other.
func TestRecordsOverTheLink(t *testing.T) {
	fast(t)
	a, b, _, _, _ := pair(t)
	ra, rb := withRecords(t, a), withRecords(t, b)
	a.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "shop api", Tool: "claude", Status: model.Idle}})
	runNode(t, a)
	runNode(t, b)
	run(t, a)
	run(t, b)

	if _, err := ra.book.Add(project.Project{Name: "shop", Folders: []string{"/src/shop"}, Tags: []string{"web"}}); err != nil {
		t.Fatal(err)
	}
	has := func(r deckRecords, here, elsewhere int) bool {
		l := r.book.List()
		return len(l) == 1 && l[0].Name == "shop" && len(l[0].Folders) == here && len(l[0].Elsewhere) == elsewhere
	}
	waitFor(t, "studio's project on attic", 3*time.Second, func() bool { return has(rb, 0, 1) })
	if _, err := rb.book.Edit("shop", func(p *project.Project) error { p.Folders = []string{"/srv/shop"}; return nil }); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "attic's folder on studio", 3*time.Second, func() bool { return has(ra, 1, 1) && has(rb, 1, 1) })

	if _, err := ra.links.Link("k3f9a2", "m7q2xd@a"); err != nil {
		t.Fatal(err)
	}
	if err := rb.pos.Apply(agentmap.Move{Nodes: map[string]agentmap.Point{"k3f9a2@s": {X: 240, Y: 0}}}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link on attic", 3*time.Second, func() bool {
		return slices.Equal(rb.links.All(), []links.Pair{{"k3f9a2@s", "m7q2xd"}})
	})
	waitFor(t, "attic's tile on studio", 3*time.Second, func() bool {
		s, ok := ra.pos.Spots()["k3f9a2"]
		return ok && s.Hand && s == rb.pos.Spots()["k3f9a2@s"]
	})

	// A rank is the agent's, kept by its machine and sent with it (the
	// agent index), not on the shared feed.
	if err := a.s.Store.SetRank("k3f9a2", 80); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rank on attic", 3*time.Second, func() bool { x, ok := remote(b, "k3f9a2"); return ok && x.Rank == 80 })
}
