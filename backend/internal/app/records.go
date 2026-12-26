package app

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	projectsvc "github.com/brushknight/agents-deck/backend/internal/application/services/project"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// RecordsDeps is what the shared records need.
type RecordsDeps struct {
	Demo        bool
	MachineName string // config.json's ("": from Host)
	Host        string
	Server      *server.Server // its Node, once the device listener is wired, gives other machines' tags
}

// RecordsModule is the workspace's shared feed and the records on it
// (services/records): projects, links, the map and workspace settings.
// Feed is nil on a demo deck, and when feed.db can't be opened: the deck
// then keeps them in its own files, as before the feed.
type RecordsModule struct {
	Feed     *feed.Service
	HLC      *clock.HLC
	Name     string // this machine's name in the workspace
	IDs      records.MachineIDs
	Projects *records.Projects
	Settings *records.Settings

	links     *records.Links
	positions *records.Positions
}

// NewRecordsModule opens the shared feed (feed.db in the data folder) on
// this machine's clock (clock.json), whether or not this machine is in a
// workspace: a machine that joins one later has its records there
// already.
func NewRecordsModule(d RecordsDeps) *RecordsModule {
	m := &RecordsModule{}
	if d.Demo {
		return m
	}
	m.Name = machineName(d.MachineName, d.Host)
	m.HLC = node.OpenHLC(m.Name, paths.Data(), time.Now)
	db, err := feeddb.Open(filepath.Join(paths.Data(), feeddb.File))
	if err != nil {
		log.Printf("the shared feed is off, projects, links and the map stay in this machine's files: %v", err)
		return m
	}
	f, err := feed.New(db, m.HLC, time.Now)
	if err != nil {
		_ = db.Close()
		log.Printf("the shared feed is off, projects, links and the map stay in this machine's files: %v", err)
		return m
	}
	srv := d.Server
	m.Feed = f
	m.IDs = records.MachineIDs{Me: m.Name, Tags: func() map[string]string {
		if srv == nil || srv.Node == nil {
			return nil
		}
		machines := srv.Node.List()
		names := make([]string, 0, len(machines))
		for _, x := range machines {
			names = append(names, x.Name)
		}
		return node.Tags(srv.Node.Name, names)
	}}
	m.Projects = records.NewProjects(f, m.Name, time.Now)
	m.Settings = records.NewSettings(f)
	return m
}

func (a *App) wireFeed() {
	c := a.cfg
	a.records = NewRecordsModule(RecordsDeps{Demo: c.Demo, MachineName: c.MachineName, Host: c.Host, Server: a.web.Server})
}

// admin has the management API keep the projects and the workspace
// settings on the feed (Admin.ProjectStore, Admin.Workspace).
func (m *RecordsModule) admin(adm *admin.Admin) {
	if m == nil || m.Feed == nil {
		return
	}
	adm.ProjectStore = m.Projects
	adm.Workspace = m.Settings
}

// openLinks is the links book on the feed; nil when there is none.
func (m *RecordsModule) openLinks() *links.Book {
	if m == nil || m.Feed == nil {
		return nil
	}
	b, l, err := records.OpenLinks(m.Feed, m.IDs)
	if err != nil {
		log.Printf("links: reading the shared feed: %v", err)
	}
	m.links = l
	return b
}

// openPositions is the map on the feed; nil when there is none.
func (m *RecordsModule) openPositions() *agentmap.Positions {
	if m == nil || m.Feed == nil {
		return nil
	}
	p, pos, err := records.OpenPositions(m.Feed, m.IDs)
	if err != nil {
		log.Printf("map positions: reading the shared feed: %v", err)
	}
	m.positions = pos
	return p
}

// onAway is the workspace's onAway: the feed's, else config.json's.
func (m *RecordsModule) onAway(fromConfig func() string) func() string {
	return func() string {
		if m != nil && m.Settings != nil {
			if v := m.Settings.OnAway(); v != "" {
				return v
			}
		}
		if fromConfig == nil {
			return ""
		}
		return fromConfig()
	}
}

// watch brings in the files kept before the feed, once (migrate), then
// reloads the records whenever the feed changes, here or on another
// machine, and when the machines of the workspace change (their agents'
// tags). The screens redraw from there: the links and the map tell their
// topics, the projects rebuild the project index (adm.ProjectsChanged).
func (m *RecordsModule) watch(r *runner, srv *server.Server, adm *admin.Admin, configOnAway func() string) {
	if m == nil || m.Feed == nil {
		return
	}
	w := records.NewWatch(m.Feed, m.Projects, m.links, m.positions)
	w.OnProjects = adm.ProjectsChanged
	m.migrate(configOnAway)
	events := srv.Notifier()
	r.run("shared records", w.Run)
	r.run("shared records: machines", func(ctx context.Context) {
		machines, stop := notifier.Subscribe(events, notifier.Machines)
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-machines:
				if e.Kind == "machines" {
					w.Machines()
				}
			}
		}
	})
}

func (a *App) wireRecords() {
	a.records.watch(&a.runner, a.web.Server, a.admin.Admin, a.cfg.OnAway)
}

// close closes the feed's file, after everything else stopped.
func (m *RecordsModule) close() {
	if m != nil && m.Feed != nil {
		_ = m.Feed.Close()
	}
}

// feedImport is feed-import.json: when this machine's files went onto the
// shared feed, and what came in. While it is there, nothing is brought in
// again; the files themselves stay as they were, untouched, as a backup.
type feedImport struct {
	Version  int              `json:"version"`
	At       time.Time        `json:"at"`
	Machine  string           `json:"machine"`
	Imported records.Imported `json:"imported"`
}

// migrate brings projects.json, links.json, positions.json and
// config.json's onAway onto the feed, once (feed-import.json says it was
// done). A file that can't be read now stops it, and the next start tries
// again; a broken one is set aside (filestore) and the rest come in. What
// the feed has already stays: Migrate only adds.
func (m *RecordsModule) migrate(configOnAway func() string) {
	if _, err := os.Stat(paths.FeedImport()); err == nil {
		return
	}
	var in records.Legacy
	var projectsFile struct {
		Projects []project.Project `json:"projects"`
	}
	if err := readOld(paths.Projects(), &projectsFile); err != nil {
		log.Printf("projects, links and the map stay off the shared feed until the next start: %v", err)
		return
	}
	for _, p := range projectsFile.Projects {
		if p.ID == "" { // kept by a version before ids
			p.ID = projectsvc.NewID()
		}
		in.Projects = append(in.Projects, p)
	}
	raw, err := os.ReadFile(paths.Links())
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		log.Printf("projects, links and the map stay off the shared feed until the next start: %v", err)
		return
	default:
		if in.Links, err = links.Parse(filepath.Base(paths.Links()), raw); err != nil {
			log.Printf("links.json isn't brought onto the shared feed (it stays as it is): %v", err)
		}
	}
	raw, err = os.ReadFile(paths.Positions())
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		log.Printf("projects, links and the map stay off the shared feed until the next start: %v", err)
		return
	default:
		in.Positions = raw
	}
	if configOnAway != nil {
		in.OnAway = configOnAway()
	}
	out, err := records.Migrate(m.Projects, m.links, m.positions, m.Settings, in)
	if errors.Is(err, agentmap.ErrNotPositions) {
		log.Printf("positions.json isn't brought onto the shared feed (it stays as it is): %v", err)
		in.Positions = nil
		out, err = records.Migrate(m.Projects, m.links, m.positions, m.Settings, in)
	}
	if err != nil {
		log.Printf("projects, links and the map stay off the shared feed until the next start: %v", err)
		return
	}
	if err := filestore.WriteJSON(paths.FeedImport(), feedImport{Version: 1, At: time.Now().UTC(), Machine: m.Name, Imported: out}); err != nil {
		log.Printf("the shared feed: %s not written, the files will be brought in again (nothing is added twice): %v", filepath.Base(paths.FeedImport()), err)
	}
	log.Printf("the shared feed: brought in %d projects (%d joined one of the same name), %d links, %d map spots; the old files stay as they were",
		out.Projects, out.Merged, out.Links, out.Spots)
	if out.Skipped > 0 {
		log.Printf("the shared feed: %d links or map spots of agents on machines this one doesn't know now were left in the old files", out.Skipped)
	}
}

// readOld reads a JSON file kept before the feed: none is no error, nor
// is a broken one (set aside, filestore says so in the log); one that
// can't be read now is.
func readOld(path string, v any) error {
	err := filestore.ReadJSONKeep(path, v)
	var bad *filestore.BadError
	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.As(err, &bad) {
		return nil
	}
	return err
}
