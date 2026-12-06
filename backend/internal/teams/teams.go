// Package teams holds the team file (teams.json in the data folder): who
// leads which project's agents, and who reports to whom. It is the only
// source of the hierarchy lines on the agent map; projects only group.
package teams

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// Version is the team file format this deck reads and writes.
const Version = 1

// MaxAgents caps how many agent ids one file may name, so a bad PUT can't
// make every snapshot slow.
const MaxAgents = 1000

// File is teams.json. Agents are named by their deck id, which stays the
// same across a restart or resume; another machine's agent by <id>@<tag>.
type File struct {
	Version int `json:"version"`
	// Root is the top agent: team leads report to it unless ReportsTo says
	// otherwise. "" = no top agent.
	Root  string `json:"root"`
	Teams []Team `json:"teams"`
	// ReportsTo gives an agent its parent by hand: agent id -> parent id.
	ReportsTo map[string]string `json:"reportsTo"`
}

// Team is one project's team: its members report to its lead.
type Team struct {
	Name    string   `json:"name"`
	Project string   `json:"project"` // the project's name (any case) or id
	Lead    string   `json:"lead"`
	Members []string `json:"members"`
}

// Empty is the file a deck starts with: no teams, nobody reports to anyone.
func Empty() File {
	return File{Version: Version, Teams: []Team{}, ReportsTo: map[string]string{}}
}

var idRe = regexp.MustCompile(`^[a-z0-9]{1,40}(@[A-Za-z0-9._-]{1,40})?$`)

// ValidID says whether s is shaped like a deck agent id.
func ValidID(s string) bool { return idRe.MatchString(s) }

// Parents works out the parent of every agent the file names: members report
// to their team's lead, ReportsTo names a parent by hand and wins over a team
// (so a member or a lead can be moved without editing the team), and a lead
// with neither reports to Root. One agent in two teams with different leads
// is an error. Agents the file doesn't name aren't in the map: Place gives
// them Root.
func (f File) Parents() (map[string]string, error) {
	out, err := f.explicit()
	if err != nil {
		return nil, err
	}
	if f.Root != "" {
		for _, t := range f.Teams {
			if _, ok := out[t.Lead]; !ok && t.Lead != f.Root {
				out[t.Lead] = f.Root
			}
		}
	}
	return out, nil
}

// explicit is the parents the file names outright: team membership, then
// ReportsTo on top of it.
func (f File) explicit() (map[string]string, error) {
	out := map[string]string{}
	team := map[string]string{} // member -> the team that set it
	for _, t := range f.Teams {
		for _, m := range t.Members {
			if old, ok := out[m]; ok && old != t.Lead {
				return nil, fmt.Errorf("%s has two parents: %s (team %s) and %s (team %s)", m, old, team[m], t.Lead, t.Name)
			}
			out[m], team[m] = t.Lead, t.Name
		}
	}
	for child, parent := range f.ReportsTo {
		out[child] = parent
	}
	return out, nil
}

// Check says what is wrong with the file, in plain words; nil when it can be
// saved. An id of an agent that is gone is fine: the map shows it as gone.
func (f File) Check() error {
	if f.Version != Version {
		return fmt.Errorf("version must be %d", Version)
	}
	if f.Root != "" && !ValidID(f.Root) {
		return fmt.Errorf("root %q isn't an agent id", f.Root)
	}
	n := 0
	names := map[string]bool{}
	for i, t := range f.Teams {
		if t.Name == "" {
			return fmt.Errorf("team %d has no name", i+1)
		}
		if names[t.Name] {
			return fmt.Errorf("two teams are called %q", t.Name)
		}
		names[t.Name] = true
		if !ValidID(t.Lead) {
			return fmt.Errorf("team %s: lead %q isn't an agent id", t.Name, t.Lead)
		}
		for _, m := range t.Members {
			if !ValidID(m) {
				return fmt.Errorf("team %s: member %q isn't an agent id", t.Name, m)
			}
			if m == t.Lead {
				return fmt.Errorf("team %s: %s is its lead and a member", t.Name, m)
			}
			if m == f.Root {
				return fmt.Errorf("team %s: %s is the root and can't report to anyone", t.Name, m)
			}
		}
		n += 1 + len(t.Members)
	}
	for c, p := range f.ReportsTo {
		if !ValidID(c) || !ValidID(p) {
			return fmt.Errorf("reportsTo %q: %q: both must be agent ids", c, p)
		}
		if c == f.Root {
			return fmt.Errorf("%s is the root and can't report to anyone", c)
		}
		n++
	}
	if n > MaxAgents {
		return fmt.Errorf("the file names more than %d agents", MaxAgents)
	}
	parents, err := f.Parents()
	if err != nil {
		return err
	}
	for start := range parents {
		seen := map[string]bool{start: true}
		for at := start; ; {
			p, ok := parents[at]
			if !ok {
				break
			}
			if seen[p] {
				return fmt.Errorf("%s reports to itself through %s: a loop", p, at) // p is in the loop; start may only lead to it
			}
			seen[p] = true
			at = p
		}
	}
	return nil
}

// Book is the team file on disk and in memory. Subscribers hear about every
// saved change.
type Book struct {
	path  string // "" = memory only (demo, tests)
	mu    sync.Mutex
	f     File
	known bool // the file was read (or there is none), or a team file was saved since
	subs  map[chan struct{}]bool
}

// Open reads the team file at path ("" = memory only). A missing file is an
// empty one; a file that doesn't parse or check is an error, and the book
// starts empty so the deck still runs, but not known (see Known).
func Open(path string) (*Book, error) {
	b := &Book{path: path, f: Empty(), subs: map[chan struct{}]bool{}}
	if path == "" {
		b.known = true
		return b, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		b.known = true
		return b, nil
	}
	if err != nil {
		return b, err
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		return b, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if err := f.Check(); err != nil {
		return b, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	b.f = normal(f)
	b.known = true
	return b, nil
}

// Known reports whether the book holds the real hierarchy: the team file
// was read, or there is none, or one was saved since. Until then the map's
// tree is flat only because the file wasn't read, so no view is upgraded to
// a new arrangement on it (see Views.Show).
func (b *Book) Known() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.known
}

// Get is the team file as it stands.
func (b *Book) Get() File {
	b.mu.Lock()
	defer b.mu.Unlock()
	return clone(b.f)
}

// Set checks f and saves it (mode 0600), then tells every subscriber.
func (b *Book) Set(f File) error {
	if err := f.Check(); err != nil {
		return err
	}
	f = normal(f)
	b.mu.Lock()
	if b.path != "" {
		raw, _ := json.MarshalIndent(f, "", "  ")
		if err := writeFile(b.path, append(raw, '\n')); err != nil {
			b.mu.Unlock()
			return err
		}
	}
	b.f = clone(f)
	b.known = true
	subs := make([]chan struct{}, 0, len(b.subs))
	for c := range b.subs {
		subs = append(subs, c)
	}
	b.mu.Unlock()
	for _, c := range subs {
		select {
		case c <- struct{}{}:
		default: // it has a change waiting already
		}
	}
	return nil
}

// Subscribe returns a channel that gets a value after each saved change, and
// the function that stops it.
func (b *Book) Subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[c] = true
	b.mu.Unlock()
	return c, func() {
		b.mu.Lock()
		delete(b.subs, c)
		b.mu.Unlock()
	}
}

// writeFile replaces path with data atomically, readable by the owner only.
func writeFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".teams-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// normal gives f empty lists and maps instead of nil, so the JSON is the same
// shape every time.
func normal(f File) File {
	if f.Teams == nil {
		f.Teams = []Team{}
	}
	for i := range f.Teams {
		if f.Teams[i].Members == nil {
			f.Teams[i].Members = []string{}
		}
	}
	if f.ReportsTo == nil {
		f.ReportsTo = map[string]string{}
	}
	return f
}

func clone(f File) File {
	out := File{Version: f.Version, Root: f.Root, Teams: make([]Team, len(f.Teams)), ReportsTo: make(map[string]string, len(f.ReportsTo))}
	for i, t := range f.Teams {
		t.Members = append([]string{}, t.Members...)
		out.Teams[i] = t
	}
	for k, v := range f.ReportsTo {
		out.ReportsTo[k] = v
	}
	return out
}
