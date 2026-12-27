package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/notifier"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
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
// Feed is nil on a demo deck, and when feed.db can't be opened. Before the
// records went onto the feed (no feed-import.json), the deck then keeps
// them in its own files, as before the feed; after, those files are old,
// so it shows them but refuses every change (Problem).
type RecordsModule struct {
	Feed     *feed.Service
	HLC      *clock.HLC
	Name     string // this machine's name in the workspace (pinName)
	IDs      records.MachineIDs
	Projects *records.Projects
	Settings *records.Settings
	// Problem: the feed can't be opened, though the records are on it
	// ("": it opened, or they never went onto it).
	Problem string

	links     *records.Links
	positions *records.Positions
	// rebuildRetry is signalled when RebuildOwn's write at sealing failed.
	rebuildRetry chan struct{}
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
	var from []string
	var kept pinFile
	m.Name, from, kept = pinName(d.MachineName, d.Host, paths.MachineName())
	m.HLC = node.OpenHLC(m.Name, paths.Data(), time.Now)
	off := func(err error) *RecordsModule {
		if _, serr := os.Stat(paths.FeedImport()); serr == nil {
			m.Problem = fmt.Sprintf("the shared feed (%s) can't be opened: %v. Projects, links and the map are shown as they were before they went onto it, and can't be changed until it opens", feeddb.File, err)
			log.Printf("%s", m.Problem)
			return m
		}
		log.Printf("the shared feed is off, projects, links and the map stay in this machine's files: %v", err)
		return m
	}
	db, err := feeddb.Open(filepath.Join(paths.Data(), feeddb.File))
	if err != nil {
		return off(err)
	}
	f, err := feed.New(db, m.HLC, time.Now)
	if err != nil {
		_ = db.Close()
		return off(err)
	}
	srv := d.Server
	m.Feed = f
	m.Settings = records.NewSettings(f)
	m.Settings.KeepTrust(trustFile(paths.PlacementTrust()))
	if len(from) > 0 { // on the new name's clock, before anything else writes
		m.rename(from, kept)
	}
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
	m.Projects.IsDir = isDir
	if home, err := os.UserHomeDir(); err == nil {
		m.Projects.Home = home // folders written here are kept in full
	}
	// When this machine seals its writes (a feed key and a workspace),
	// what it can tell is its own of the folders and tiles kept in its
	// name from before is written again, sealed (records.RebuildOwn).
	// A write that fails is tried again under the app (watch), each time
	// from the feed and positions.json as they are then.
	m.rebuildRetry = make(chan struct{}, 1)
	f.OnLegacy(func(legacy []replica.Entry) {
		if m.rebuild(legacy) != nil {
			select {
			case m.rebuildRetry <- struct{}{}:
			default:
			}
		}
	})
	return m
}

// rebuild is records.RebuildOwn over this machine's folders and
// positions.json, read now.
func (m *RecordsModule) rebuild(legacy []replica.Entry) error {
	return records.RebuildOwn(m.Feed, m.Name, records.OwnFolders{IsDir: isDir, Home: m.Projects.Home,
		Listed: listedFolders(m.Projects.Home)}, localSpots())(legacy)
}

// trustFile keeps the placement rules this machine trusts (records.TrustFile),
// owner-only, in the data folder: never on the shared feed.
type trustFile string

// Load reads the file by the careful rule (filestore.Load): one that
// doesn't parse is set aside and none is trusted until rules are trusted
// again; one that can't be read now is an error, and isn't saved over.
func (f trustFile) Load() (map[string]records.Trusted, error) {
	var m map[string]records.Trusted
	if o, err := filestore.Load(string(f), &m); o == filestore.NotNow {
		return nil, err
	}
	return m, nil
}

func (f trustFile) Save(m map[string]records.Trusted) error { return filestore.WriteJSON(string(f), m) }

// localSpots is this machine's own positions.json, by local agent id (nil:
// none, or it can't be read).
func localSpots() map[string]agentmap.Spot {
	raw, err := os.ReadFile(paths.Positions())
	if err != nil {
		return nil
	}
	var d struct {
		Agents map[string]agentmap.Spot `json:"agents"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return nil
	}
	return d.Agents
}

// listedFolders is the folders of this machine's projects.json, kept
// from before the feed, in full (~ expanded with home); nil: none, or it
// can't be read.
func listedFolders(home string) map[string]bool {
	var file struct {
		Projects []project.Project `json:"projects"`
	}
	raw, err := os.ReadFile(paths.Projects())
	if err != nil || json.Unmarshal(raw, &file) != nil {
		return nil
	}
	out := map[string]bool{}
	for _, p := range file.Projects {
		for _, f := range append(slices.Clone(p.Folders), p.Folder) {
			f = strings.TrimSpace(f)
			if home != "" && (f == "~" || strings.HasPrefix(f, "~/")) {
				f = filepath.Join(home, f[1:])
			}
			if filepath.IsAbs(f) {
				out[filepath.Clean(f)] = true
			}
		}
	}
	return out
}

// isDir: path is a folder on this computer.
func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// pinFile is machine.json: this machine's name in the workspace and,
// while a rename hasn't finished, the name it is renaming to and the
// names its records may still be under (its records may be under any of
// them, if the move worked and the new name wasn't kept). Once a rename
// finished, only the name is kept: an old name may be another machine's
// later, and a rename then must not take that machine's records.
type pinFile struct {
	Name     string   `json:"name"`
	Renaming string   `json:"renaming,omitempty"`
	From     []string `json:"from,omitempty"`
}

// pinName is this machine's name in the workspace: config.json's
// machineName when set, else the name kept in machine.json (pin), else
// one from the host name, kept there from now on. Every record on the
// shared feed names the machine its folders, agents and tiles are on, so
// the name mustn't follow the host name when it changes by itself (the
// network renaming studio to studio-2).
//
// A name that differs from the one kept is a rename, and so is a rename
// begun and not finished: from is every name this machine's records may
// still be under (the kept one, and while a rename hasn't finished, the
// one it was renaming to and the ones it was moving from), and the caller
// moves them (rename) before keeping the new name.
func pinName(configured, host, pin string) (name string, from []string, kept pinFile) {
	_ = filestore.ReadJSON(pin, &kept)
	switch {
	case configured != "":
		name = configured
	case kept.Name != "":
		name = kept.Name
	default:
		name = machineName("", host)
	}
	if kept.Name == "" {
		keepName(pin, pinFile{Name: name})
		return name, nil, kept
	}
	if name == kept.Name && kept.Renaming == "" {
		return name, nil, kept
	}
	for _, n := range append([]string{kept.Name, kept.Renaming}, kept.From...) {
		if n != "" && n != name && !slices.Contains(from, n) {
			from = append(from, n)
		}
	}
	return name, from, kept
}

// keepName writes machine.json (pin).
func keepName(pin string, f pinFile) {
	if err := filestore.WriteJSON(pin, f); err != nil {
		log.Printf("this machine's name (%s) not kept in %s: %v", f.Name, filepath.Base(pin), err)
	}
}

// rename moves this machine's records on the feed from every name they
// may be under (from) to its new one (records.Rename). machine.json says
// the rename began first, with every name it moves from, so a move done
// whose new name then wasn't kept is finished from all of them at the
// next start, whatever name it asks for. Once the move worked, only the
// new name is kept. When it fails, the next start tries again.
func (m *RecordsModule) rename(from []string, kept pinFile) {
	pin := paths.MachineName()
	keepName(pin, pinFile{Name: kept.Name, Renaming: m.Name, From: from})
	out, err := m.Settings.Rename(from, m.Name) // its trusted placement rules stay trusted
	if err != nil {
		log.Printf("this machine is %s now (machineName in config.json), but its records on the shared feed are still under %s; the next start tries again: %v", m.Name, strings.Join(from, ", "), err)
		return
	}
	keepName(pin, pinFile{Name: m.Name})
	log.Printf("this machine is %s now (it was %s): its %d folders, %d links and %d map tiles moved to the new name", m.Name, kept.Name, out.Folders, out.Links, out.Spots)
	if out.Rules > 0 {
		log.Printf("%d placement rules now send agents to %s; the other machines show them as not confirmed until someone there runs agentctl machines start-on --confirm", out.Rules, m.Name)
	}
}

func (a *App) wireFeed() {
	c := a.cfg
	a.records = NewRecordsModule(RecordsDeps{Demo: c.Demo, MachineName: c.MachineName, Host: c.Host, Server: a.web.Server})
	if a.records.Name != "" { // the node manager uses the same name
		a.cfg.MachineName = a.records.Name
	}
}

// admin has the management API keep the projects and the workspace
// settings on the feed (Admin.ProjectStore, Admin.Workspace), or refuse
// to change the projects while the feed can't be opened (Problem).
func (m *RecordsModule) admin(adm *admin.Admin) {
	if m == nil {
		return
	}
	adm.FeedProblem = m.Problem
	if m.Feed == nil {
		return
	}
	adm.ProjectStore = m.Projects
	adm.Workspace = m.Settings
	adm.Placement = m.Settings
	adm.FolderProblem = m.Projects.Unusable
}

// errFrozen is the answer to a change of the links or the map while the
// feed can't be opened (Problem).
func (m *RecordsModule) errFrozen() error {
	return errors.New("can't be changed now: " + m.Problem)
}

// openLinks is the links book on the feed; nil when there is none. While
// the feed can't be opened after the records went onto it, links.json as
// it was, every change refused.
func (m *RecordsModule) openLinks() *links.Book {
	if m != nil && m.Problem != "" {
		var pairs []links.Pair
		if raw, err := os.ReadFile(paths.Links()); err == nil {
			pairs, _ = links.Parse(filepath.Base(paths.Links()), raw)
		}
		return links.New(pairs, func([]byte) error { return m.errFrozen() })
	}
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

// openPositions is the map on the feed; nil when there is none. While
// the feed can't be opened after the records went onto it, positions.json
// as it was, every change refused (a new agent's tile shows, and isn't
// kept).
func (m *RecordsModule) openPositions() *agentmap.Positions {
	if m != nil && m.Problem != "" {
		p := agentmap.New(func([]byte) error { return m.errFrozen() })
		if raw, err := os.ReadFile(paths.Positions()); err == nil {
			_ = p.Restore(raw)
		}
		return p
	}
	if m == nil || m.Feed == nil {
		return nil
	}
	p, pos, err := records.OpenPositions(m.Feed, m.IDs, viewFile{})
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
	w := m.settle(adm, configOnAway)
	srv.Placement = m.Settings.Placement // where new agents of a project start
	events := srv.Notifier()
	r.run("shared records", w.Run)
	r.run("shared records: rebuild", func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.rebuildRetry:
				records.RetryRebuild(ctx, m.Feed.Legacy, m.rebuild)
			}
		}
	})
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

// settle brings the old files in (migrate), repairs what an earlier build
// wrote (repairFolders, restoreSpots), and has the project index and the
// map read the feed, all before anything else runs: the map places tiles
// by the agents' projects, so it must not start on a project index built
// before the projects were in (the map module reads the list while the
// app is wired, before this).
func (m *RecordsModule) settle(adm *admin.Admin, configOnAway func() string) *records.Watch {
	w := records.NewWatch(m.Feed, m.Projects, m.links, m.positions)
	w.OnProjects = adm.ProjectsChanged
	m.migrate(configOnAway)
	m.repairFolders()
	m.restoreSpots()
	w.Once()
	adm.ProjectsChanged()
	return w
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
	// SetAside: a broken projects.json, moved here and not brought in.
	SetAside string `json:"setAside,omitempty"`
	// HandRestored: when the hand-placed tiles an earlier build moved
	// were put back from positions.json (restoreSpots); once only.
	HandRestored *time.Time `json:"handRestored,omitempty"`
	// HandRepaired: when the same was done again for tiles another
	// machine's map replaced before tiles were ranked; once only.
	HandRepaired *time.Time `json:"handRepaired,omitempty"`
	// HandRepaired2: when the same was done again for tiles the earlier
	// build placed at start whatever their project
	// (records.StartWindow); once only.
	HandRepaired2 *time.Time `json:"handRepaired2,omitempty"`
}

// migrate brings projects.json, links.json, positions.json (or the older
// map-views.json) and config.json's onAway onto the feed, once
// (feed-import.json says it was done). A file that can't be read now stops
// it, and the next start tries again; a broken projects.json is set aside
// (filestore), said loudly in the log and in feed-import.json, and the
// rest come in. What the feed has already stays: Migrate only adds (and
// puts back map tiles the map placed by itself).
func (m *RecordsModule) migrate(configOnAway func() string) {
	if _, err := os.Stat(paths.FeedImport()); err == nil {
		return
	}
	var in records.Legacy
	var projectsFile struct {
		Projects []project.Project `json:"projects"`
	}
	aside, err := readOld(paths.Projects(), &projectsFile)
	if err != nil {
		log.Printf("projects, links and the map stay off the shared feed until the next start: %v", err)
		return
	}
	if aside != "" {
		log.Printf("WARNING: projects.json is broken and none of its projects went onto the shared feed; it is kept as %s. Fix that file, put it back as projects.json and remove %s: the next start brings it in (nothing is added twice)",
			aside, filepath.Base(paths.FeedImport()))
	}
	for _, p := range projectsFile.Projects {
		if p.ID == "" { // kept by a version before ids
			p.ID = legacyID(p.Name)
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
		in.Positions = oldViews()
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
	if err := filestore.WriteJSON(paths.FeedImport(), feedImport{Version: 1, At: time.Now().UTC(), Machine: m.Name, Imported: out, SetAside: aside}); err != nil {
		log.Printf("the shared feed: %s not written, the files will be brought in again (nothing is added twice): %v", filepath.Base(paths.FeedImport()), err)
	}
	log.Printf("the shared feed: brought in %d projects (%d joined one of the same name), %d links, %d map spots; the old files stay as they were",
		out.Projects, out.Merged, out.Links, out.Spots)
	if out.Skipped > 0 {
		log.Printf("the shared feed: %d links or map spots of other machines' agents were left in the old files (each machine brings in its own map tiles)", out.Skipped)
	}
}

// restoreSpots puts back, once, the hand-placed tiles earlier builds
// replaced: one placed the map before it had read the project list, so a
// tile placed by hand in a project went to the place for agents with none;
// and before tiles were ranked, another machine's map placing this
// machine's agents by itself replaced them everywhere. Only those shapes
// come back, from positions.json (or map-views.json), which stays as it
// was: a tile removed, dragged or laid out since stays as it is
// (records.Positions.RestoreHand). feed-import.json says it was done
// (handRestored for the first, handRepaired for the second, handRepaired2
// for tiles placed at start with their project: a deck that did the first
// ones runs again for the next).
func (m *RecordsModule) restoreSpots() {
	var mk feedImport
	raw, err := os.ReadFile(paths.FeedImport())
	if err != nil || json.Unmarshal(raw, &mk) != nil || mk.HandRepaired2 != nil || m.positions == nil {
		return
	}
	old, err := os.ReadFile(paths.Positions())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		old = oldViews()
	case err != nil:
		log.Printf("the shared feed: hand-placed map tiles not checked yet (the next start tries again): %v", err)
		return
	}
	if len(old) > 0 {
		n, err := m.positions.RestoreHand(old, mk.At)
		switch {
		case errors.Is(err, agentmap.ErrNotPositions):
		case err != nil:
			log.Printf("the shared feed: hand-placed map tiles not checked yet (the next start tries again): %v", err)
			return
		case n > 0:
			log.Printf("the shared feed: %d hand-placed map tiles put back where they were", n)
		}
	}
	now := time.Now().UTC()
	if mk.HandRestored == nil {
		mk.HandRestored = &now
	}
	if mk.HandRepaired == nil {
		mk.HandRepaired = &now
	}
	mk.HandRepaired2 = &now
	if err := filestore.WriteJSON(paths.FeedImport(), mk); err != nil {
		log.Printf("the shared feed: %s not written, the map tiles are checked again next start: %v", filepath.Base(paths.FeedImport()), err)
	}
}

// repairFolders writes this machine's project folders on the feed in full
// (~ expanded, cleaned), for a feed an earlier build wrote them to as
// projects.json has them ("~/dev/shop"): the list showed none of those.
// It runs on every start and does nothing once they are.
func (m *RecordsModule) repairFolders() {
	n, err := m.Projects.RepairFolders()
	switch {
	case err != nil:
		log.Printf("the shared feed: this machine's project folders not written in full yet (the next start tries again): %v", err)
	case n > 0:
		log.Printf("the shared feed: %d of this machine's project folders written in full (~ expanded)", n)
	}
	if p := m.Projects.Unusable(); p != "" {
		log.Printf("WARNING: %s", p)
	}
}

// readOld reads a JSON file kept before the feed: none is no error, nor
// is a broken one (set aside: where it is now is aside); one that can't
// be read now is.
func readOld(path string, v any) (aside string, err error) {
	err = filestore.ReadJSONKeep(path, v)
	var bad *filestore.BadError
	switch {
	case err == nil || errors.Is(err, fs.ErrNotExist):
		return "", nil
	case errors.As(err, &bad):
		if bad.Aside == "" {
			return path, nil
		}
		return bad.Aside, nil
	}
	return "", err
}

// legacyID is the id of a project kept by a version before ids: from its
// name, so an import tried again, or the same project brought in on two
// machines, gives the same id.
func legacyID(name string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name))))
	return "p" + hex.EncodeToString(sum[:4])
}

// oldViews is map-views.json, the map's older file, in positions.json's
// shape; nil when there is none or it can't be used.
func oldViews() []byte {
	raw, err := os.ReadFile(paths.MapViews())
	if err != nil {
		return nil
	}
	doc, err := agentmap.ViewsAsPositions(raw, filepath.Base(paths.MapViews()))
	if err != nil {
		log.Printf("map-views.json isn't brought onto the shared feed (it stays as it is): %v", err)
		return nil
	}
	return doc
}

// viewFile is where this machine's map opens (map-view.json): each screen
// keeps its own zoom and centre. With none yet, positions.json's (or
// map-views.json's) view, the one this machine kept before the shared feed.
type viewFile struct{}

func (viewFile) Load() (records.View, bool, error) {
	var v records.View
	raw, err := os.ReadFile(paths.MapView())
	switch {
	case err == nil:
		if json.Unmarshal(raw, &v) == nil && v.Zoom > 0 {
			return v, true, nil
		}
	case !errors.Is(err, fs.ErrNotExist):
		return v, false, err
	}
	old, err := os.ReadFile(paths.Positions())
	if errors.Is(err, fs.ErrNotExist) {
		old = oldViews()
	} else if err != nil {
		return v, false, err
	}
	if json.Unmarshal(old, &v) == nil && v.Zoom > 0 {
		return v, true, nil
	}
	return records.View{}, false, nil
}

func (viewFile) Save(v records.View) error { return filestore.WriteJSON(paths.MapView(), v) }
