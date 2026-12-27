// Package records keeps the workspace's shared records on the shared feed
// (services/feed), so every machine of a workspace sees the same ones:
//
//   - projects (projects.go): name, tool, account, hat and tags shared,
//     folders kept per machine;
//   - the links between agents (links.go);
//   - the agent map's spots (positions.go; where it opens is each
//     machine's own);
//   - workspace settings (settings.go).
//
// The services that use them keep their own types and rules: the project
// book (services/project) gets a repository.ProjectRepository, the links
// and the map their domain books (links.Book, agentmap.Positions), whose
// saves go to the feed and which reload when the feed changes (Watch).
// Migrate brings the files a deck kept before (projects.json, links.json,
// positions.json, config.json's onAway) onto the feed, once.
//
// What is on the feed is in docs/architecture/feed.md ("The records").
package records

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// The feed's collections for the records.
const (
	CollProjects = "project"
	CollLinks    = "link"
	CollMap      = "map"
	CollSettings = "setting"
)

// Feed is what the records need of the shared feed (feed.Service).
type Feed interface {
	Do(ops ...feed.Op) error
	Adopt(es []replica.Entry) (int, error)
	Get(collection, key string, out any) (bool, error)
	List(collection string) (map[string]json.RawMessage, error)
	ListStamped(collection string) (map[string]feed.Stamped, error)
	Members(collection, key string) ([]string, error)
	MembersBy(collection, key string) ([]feed.Member, error)
	OnChange(fn func(collections []string))
	OnBeforeReset(fn func(why feed.ResetReason))
	OnResetKeep(fn func(why feed.ResetReason) []feed.Op)
	OnReset(fn func(why feed.ResetReason))
}

// IDs turns agent ids between this machine's view and the workspace's.
// This machine shows its own agents as `k3f9a2` and another machine's as
// `k3f9a2@s` (that machine's tag, which depends on the machines it knows);
// the feed keeps every agent as `k3f9a2@<machine name>`, the same on every
// machine.
type IDs interface {
	// Global is the workspace's id for an id as this machine shows it;
	// false for an id of a machine this one doesn't know.
	Global(local string) (string, bool)
	// Local is the id this machine shows for a workspace id; false for an
	// agent of a machine this one doesn't know (yet).
	Local(global string) (string, bool)
}

// MachineIDs is IDs for this machine (Me) and the tags it gives the
// others (Tags: machine name to tag, asked on every call; nil: no other
// machines).
type MachineIDs struct {
	Me   string
	Tags func() map[string]string
}

func (m MachineIDs) tags() map[string]string {
	if m.Tags == nil {
		return nil
	}
	return m.Tags()
}

// Fixed is m with the tags as they are now, so ids read or written in one
// go are turned with one view of the machines, even while they change.
func (m MachineIDs) Fixed() IDs {
	tags := m.tags()
	return MachineIDs{Me: m.Me, Tags: func() map[string]string { return tags }}
}

// fixed is ids with one view of the machines (MachineIDs.Fixed), for one
// load or save.
func fixed(ids IDs) IDs {
	if f, ok := ids.(interface{ Fixed() IDs }); ok {
		return f.Fixed()
	}
	return ids
}

// Global: k3f9a2 is k3f9a2@<Me>; k3f9a2@s is k3f9a2@<the machine tagged s>.
func (m MachineIDs) Global(local string) (string, bool) {
	id, tag, remote := strings.Cut(local, "@")
	if id == "" {
		return "", false
	}
	if !remote {
		return id + "@" + m.Me, true
	}
	for name, t := range m.tags() {
		if t == tag {
			return id + "@" + name, true
		}
	}
	return "", false
}

// Local: k3f9a2@<Me> is k3f9a2; k3f9a2@<another> is k3f9a2@<its tag>.
func (m MachineIDs) Local(global string) (string, bool) {
	id, machine, ok := strings.Cut(global, "@")
	if !ok || id == "" || machine == "" {
		return "", false
	}
	if machine == m.Me {
		return id, true
	}
	if t, ok := m.tags()[machine]; ok {
		return id + "@" + t, true
	}
	return "", false
}

// Watch tells the records what changed on the feed, here or on another
// machine, so they reload and the screens redraw. Make it before the feed
// is used; Run does the work.
type Watch struct {
	// OnProjects is called after the projects changed (the project index
	// is rebuilt there, and the screens redraw); after duplicates were
	// settled (Projects.Settle).
	OnProjects func()

	projects  *Projects
	links     *Links
	positions *Positions

	feed  Feed
	mu    sync.Mutex
	dirty map[string]bool
	wake  chan struct{}
	kept  int // how many writes the last reset kept (keep), for putBack's log
}

// NewWatch watches f for the records given (any may be nil).
func NewWatch(f Feed, p *Projects, l *Links, pos *Positions) *Watch {
	w := &Watch{feed: f, projects: p, links: l, positions: pos, dirty: map[string]bool{}, wake: make(chan struct{}, 1)}
	f.OnChange(w.changed)
	f.OnResetKeep(w.keep)
	f.OnReset(w.putBack)
	return w
}

// changed runs on the writer's goroutine: it marks and wakes, nothing
// more (feed.Service.OnChange). No collections (after a reset) is all of
// them.
func (w *Watch) changed(collections []string) {
	if collections == nil && w.projects != nil {
		w.projects.resetDone() // told after every reset, one that failed too
	}
	if collections == nil {
		collections = []string{CollProjects, CollLinks, CollMap, CollSettings}
	}
	w.mu.Lock()
	for _, c := range collections {
		w.dirty[c] = true
	}
	w.mu.Unlock()
	if w.projects != nil {
		for _, c := range collections {
			if c == CollProjects {
				w.projects.invalidate()
			}
		}
	}
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// keep and putBack carry this machine's own part of the records across a
// reset of the feed when it leaves a workspace or is removed from one: the
// projects with a folder on this machine (with those folders, the name,
// tool, account, hat, tags, when it was made and the ids that became the
// project, so agents set to them keep it), and the links and map tiles
// between its own agents. keep runs before the feed is emptied
// (feed.Service.OnResetKeep, writes waiting), reads them from the feed as
// it is and hands them to the reset, which writes them in the same
// transaction that empties the feed: a stop part way loses none of them.
// putBack runs once that is done (OnReset, readers waiting, so none sees
// the feed half done). In a workspace
// joined later they meet its records, and a project with the same name
// joins the one there (Settle). The rest (other machines' folders,
// workspace settings, the view) belongs to the workspace left, and goes
// with it.
//
// Nothing is carried across a stale copy (feed.ResetStale: the workspace
// stopped taking it): what it holds may be what the others deleted since,
// and carrying it would bring that back. The workspace's copy comes back
// from the other machines instead.
//
// keep runs under the feed's write lock: it reads the feed only, never a
// book or the project list's edit lock, which a save waiting on that lock
// may hold.
func (w *Watch) keep(why feed.ResetReason) []feed.Op {
	if w.projects != nil {
		w.projects.resetting()
	}
	w.mu.Lock()
	w.kept = 0
	w.mu.Unlock()
	if why != feed.ResetLeft && why != feed.ResetRemoved {
		return nil
	}
	var ops []feed.Op
	var me string
	if w.projects != nil {
		me = w.projects.me
		st, err := w.projects.read()
		if err != nil {
			log.Printf("the shared feed is emptied (%s), and this machine's projects couldn't be read to keep them: %v", why, err)
		} else {
			made := map[string]int64{}
			for _, r := range st.recs {
				made[r.id] = r.made
			}
			for _, q := range w.projects.view(st) { // this machine's own folders only (see Projects)
				if len(q.Folders) == 0 {
					continue
				}
				ops = append(ops, w.projects.create(q, made[q.ID])...)
				for _, a := range q.Aliases {
					ops = append(ops, feed.PutOp(CollProjects, "alias/"+a, q.ID))
				}
			}
		}
	}
	if me == "" && w.links != nil {
		if m, ok := w.links.ids.(MachineIDs); ok {
			me = m.Me
		}
	}
	if me == "" && w.positions != nil {
		if m, ok := w.positions.ids.(MachineIDs); ok {
			me = m.Me
		}
	}
	own := func(g string) bool { return me != "" && strings.HasSuffix(g, "@"+me) }
	if w.links != nil {
		elems, err := w.feed.Members(CollLinks, linksKey)
		if err != nil {
			log.Printf("the shared feed is emptied (%s), and this machine's links couldn't be read to keep them: %v", why, err)
		}
		for _, e := range elems {
			if a, b, ok := strings.Cut(e, " "); ok && own(a) && own(b) {
				ops = append(ops, feed.AddOp(CollLinks, linksKey, e))
			}
		}
	}
	if w.positions != nil {
		regs, err := w.feed.List(CollMap)
		if err != nil {
			log.Printf("the shared feed is emptied (%s), and this machine's map tiles couldn't be read to keep them: %v", why, err)
		}
		for key, raw := range regs {
			if g, ok := strings.CutPrefix(key, spotPrefix); ok && own(g) {
				ops = append(ops, feed.PutOp(CollMap, key, raw))
			}
		}
	}
	w.mu.Lock()
	w.kept = len(ops)
	w.mu.Unlock()
	return ops
}

// putBack runs once the reset kept what keep took (see keep).
func (w *Watch) putBack(why feed.ResetReason) {
	w.mu.Lock()
	n := w.kept
	w.kept = 0
	w.mu.Unlock()
	if w.projects != nil {
		w.projects.resetDone() // readers still wait on the feed's gate until this returns
	}
	if n > 0 {
		log.Printf("the shared feed started empty (%s): this machine's own projects, links and map tiles are on it again", why)
	}
}

// Machines is told that the machines of the workspace changed: the tags of
// their agents may have, and agents of a machine just met can show now.
func (w *Watch) Machines() { w.changed([]string{CollLinks, CollMap}) }

// Run reloads what changed until ctx ends.
func (w *Watch) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		}
		w.Once()
	}
}

// Once reloads what changed since the last time (Run calls it; tests too).
func (w *Watch) Once() {
	w.mu.Lock()
	dirty := w.dirty
	w.dirty = map[string]bool{}
	w.mu.Unlock()
	if dirty[CollProjects] && w.projects != nil {
		if err := w.projects.Settle(); err != nil {
			log.Printf("projects: settling projects with the same name: %v", err)
		}
		if w.OnProjects != nil {
			w.OnProjects()
		}
	}
	if dirty[CollLinks] && w.links != nil {
		if err := w.links.Reload(); err != nil {
			log.Printf("links: reading the shared feed: %v", err)
		}
	}
	if dirty[CollMap] && w.positions != nil {
		if err := w.positions.Reload(); err != nil {
			log.Printf("map positions: reading the shared feed: %v", err)
		}
	}
}
