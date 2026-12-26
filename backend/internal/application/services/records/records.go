// Package records keeps the workspace's shared records on the shared feed
// (services/feed), so every machine of a workspace sees the same ones:
//
//   - projects (projects.go): name, tool, account, hat and tags shared,
//     folders kept per machine;
//   - the links between agents (links.go);
//   - the agent map's spots, zoom and centre (positions.go);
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
	Get(collection, key string, out any) (bool, error)
	List(collection string) (map[string]json.RawMessage, error)
	Members(collection, key string) ([]string, error)
	OnChange(fn func(collections []string))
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

	mu    sync.Mutex
	dirty map[string]bool
	wake  chan struct{}
}

// NewWatch watches f for the records given (any may be nil).
func NewWatch(f Feed, p *Projects, l *Links, pos *Positions) *Watch {
	w := &Watch{projects: p, links: l, positions: pos, dirty: map[string]bool{}, wake: make(chan struct{}, 1)}
	f.OnChange(w.changed)
	return w
}

// changed runs on the writer's goroutine: it marks and wakes, nothing
// more (feed.Service.OnChange).
func (w *Watch) changed(collections []string) {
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
