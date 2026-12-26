//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// An old data folder, as a deck from before the shared feed left it:
// projects.json with folders under ~ (some with a trailing slash, one in
// the older one-folder shape), agents.json, links.json, positions.json
// with tiles dragged into projects, and config.json's onAway. The names
// are made up.

// OldAgent is an agent of agents.json (a Claude agent whose tmux server is
// gone, as after a reboot: kept, to restore).
type OldAgent struct {
	ID, Title, Folder string // Folder under the deck's home, "~/..."
}

// Spot is a tile on the map.
type Spot struct {
	X, Y float64
	Hand bool
	// Project is the agent's project (lower case) when it was placed.
	Project string
}

// OldFolder is what goes into an old data folder.
type OldFolder struct {
	Projects []OldProject
	Agents   []OldAgent
	Links    [][2]string
	Spots    map[string]Spot // by agent id (another machine's: <id>@<tag>)
	Zoom     float64
	Center   [2]float64
}

// OldProject is a project of projects.json. Folders are "~/..." or
// "/abs" (under the deck's base folder, written with ABS/).
type OldProject struct {
	ID, Name string
	Folders  []string
	OneOnly  bool // the older shape: "folder" only
}

// Write puts the folder's files into d's data folder and makes its
// project folders under d's home.
func (o OldFolder) Write(t *testing.T, d *Deck) {
	t.Helper()
	var projects []map[string]any
	for _, p := range o.Projects {
		for _, f := range p.Folders {
			if err := os.MkdirAll(d.Expand(f), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		folders := make([]string, len(p.Folders))
		for i, f := range p.Folders {
			folders[i] = d.raw(f)
		}
		row := map[string]any{"name": p.Name, "folder": folders[0]}
		if !p.OneOnly {
			row["id"], row["folders"], row["tool"] = p.ID, folders, "claude"
		}
		projects = append(projects, row)
	}
	var agents []map[string]any
	for i, a := range o.Agents {
		dir := d.Expand(a.Folder)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		agents = append(agents, map[string]any{
			"sessionId": fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1), "transcript": "", "tmuxName": "agent-" + a.ID,
			"promptN": 0, "titleSet": true,
			"agent": map[string]any{"id": a.ID, "slot": i, "title": a.Title, "tool": "claude", "status": "idle", "cwd": dir, "folder": dir},
		})
	}
	links := [][]string{}
	for _, l := range o.Links {
		links = append(links, []string{l[0], l[1]})
	}
	spots := map[string]any{}
	for id, s := range o.Spots {
		spots[id] = map[string]any{"x": s.X, "y": s.Y, "hand": s.Hand, "project": s.Project}
	}
	files := map[string]any{
		"projects.json":  map[string]any{"projects": projects},
		"agents.json":    agents,
		"links.json":     map[string]any{"version": 1, "links": links},
		"positions.json": map[string]any{"version": 1, "zoom": o.Zoom, "center": map[string]float64{"x": o.Center[0], "y": o.Center[1]}, "agents": spots},
	}
	for name, v := range files {
		b, _ := json.MarshalIndent(v, "", "  ")
		if err := os.WriteFile(filepath.Join(d.Dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// raw is a folder as projects.json has it: ~ stays, ABS/ is the deck's
// base folder (outside its home).
func (d *Deck) raw(f string) string {
	if rest, ok := strings.CutPrefix(f, "ABS/"); ok {
		return filepath.Join(filepath.Dir(d.Home), "outside", rest)
	}
	return f
}

// Expand is a folder in full on d.
func (d *Deck) Expand(f string) string {
	f = d.raw(f)
	if f == "~" {
		return d.Home
	}
	if rest, ok := strings.CutPrefix(f, "~/"); ok {
		return filepath.Join(d.Home, rest)
	}
	return filepath.Clean(f)
}

// ---- what the deck shows ----

// MapView is GET /v1/map, the parts a migration must keep.
type MapView struct {
	Zoom   float64
	Center [2]float64
	Nodes  map[string][2]float64
	Lines  []string // "a b", sorted
}

func (d *Deck) Map() MapView {
	d.t.Helper()
	var r struct {
		Zoom   float64
		Center struct{ X, Y float64 }
		Nodes  []struct {
			ID   string
			X, Y float64
		}
		Lines [][]string
	}
	if code, b := d.API("GET", "/v1/map", nil, &r); code != http.StatusOK {
		d.t.Fatalf("%s: GET /v1/map: %d %s", d.Name, code, b)
	}
	v := MapView{Zoom: r.Zoom, Center: [2]float64{r.Center.X, r.Center.Y}, Nodes: map[string][2]float64{}}
	for _, n := range r.Nodes {
		v.Nodes[n.ID] = [2]float64{n.X, n.Y}
	}
	for _, l := range r.Lines {
		if len(l) == 2 {
			a, b := l[0], l[1]
			if b < a {
				a, b = b, a
			}
			v.Lines = append(v.Lines, a+" "+b)
		}
	}
	sort.Strings(v.Lines)
	return v
}

// ProjectFolders are the deck's projects by name, each with its folders
// on this machine in full (~ expanded, cleaned), in order.
func (d *Deck) ProjectFolders() map[string][]string {
	d.t.Helper()
	var r struct {
		Projects []struct {
			Name    string
			Folders []string
		}
	}
	if code, b := d.API("GET", "/admin/v1/projects", nil, &r); code != http.StatusOK {
		d.t.Fatalf("%s: GET /admin/v1/projects: %d %s", d.Name, code, b)
	}
	out := map[string][]string{}
	for _, p := range r.Projects {
		var fs []string
		for _, f := range p.Folders {
			fs = append(fs, d.Expand(f))
		}
		out[p.Name] = fs
	}
	return out
}

// Snapshot is everything a restart must leave as it was, as one string.
func (d *Deck) Snapshot() string {
	b, _ := json.MarshalIndent(map[string]any{"projects": d.ProjectFolders(), "map": d.Map()}, "", " ")
	return string(b)
}

// Files are the data folder's record files as they are on disk.
func (d *Deck) Files(names ...string) map[string]string {
	out := map[string]string{}
	for _, n := range names {
		out[n] = readFile(filepath.Join(d.Dir, n))
	}
	return out
}
