package archtest

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// DiagramPath is the generated layer diagram, from the root of the repository.
const DiagramPath = "docs/architecture/layers.md"

// DiagramCommand brings DiagramPath up to date, for messages.
const DiagramCommand = "cd backend && go run ./cmd/archdiagram"

// group is one box of the package diagram: the packages under any of its
// prefixes, the first group that matches winning.
type group struct {
	name     string
	about    string
	prefixes []string
}

// groups collapse the backend's packages into boxes, so the diagram stays
// readable. A package in none of them gets a box of its own, named after its
// folder under the layer (internal/infrastructure/<name>, cmd/<name>): put a
// new package into a group here when it belongs to one.
var groups = []group{
	{"domain/access", "who may do what: scope, surface, caller", []string{"internal/domain/access"}},
	{"domain/model", "the wire shapes", []string{"internal/domain/model"}},
	{"domain rules", "agents, prompts, the queue, links, the map, devices, chats and the rest", []string{"internal/domain"}},

	{"bus", "the one dispatcher: scope, lock, audit", []string{"internal/application/bus"}},
	{"apperrors", "the errors a transport can see", []string{"internal/application/apperrors"}},
	{"agentlock", "one action at a time per agent", []string{"internal/application/agentlock"}},
	{"ports/in", "the commands and queries", []string{"internal/application/ports/in"}},
	{"ports/out", "what the application needs from outside", []string{"internal/application/ports/out", "internal/application/ports/repository", "internal/application/ports/controller"}},
	{"services", "one per area", []string{"internal/application/services"}},
	{"read models", "what the screens read: the deck, the map", []string{"internal/application/readmodel"}},
	{"state", "the device registry, the agents, the queued prompts", []string{"internal/application/devices", "internal/application/store", "internal/application/queue"}},

	{"httpserver", "/v1 on its three listeners, /local, /admin/v1, /node/v1, the dashboard", []string{"internal/infrastructure/httpserver"}},
	{"mcp", "MCP tools", []string{"internal/infrastructure/mcp"}},
	{"linkpb", "the generated Deck Link protobuf code", linkpb},
	{"decklink", "boards over USB serial, Bluetooth and Wi-Fi", []string{"internal/infrastructure/decklink"}},
	{"telegram", "the Telegram bridge", []string{"internal/infrastructure/telegram"}},
	{"mdns", "LAN discovery: decks announce and find each other over multicast DNS", []string{"internal/infrastructure/mdns"}},
	{"harnesses", "tmux, the terminal, Claude Code, Codex, Orca, herdr, cmux, iTerm2, the watchers, the attach stream", []string{
		"internal/infrastructure/tmux", "internal/infrastructure/tmuxtest", "internal/infrastructure/term", "internal/infrastructure/attach",
		"internal/infrastructure/claude", "internal/infrastructure/codex", "internal/infrastructure/orca",
		"internal/infrastructure/herdr", "internal/infrastructure/cmux", "internal/infrastructure/iterm2",
		"internal/infrastructure/daemon",
	}},
	{"boards and releases", "serial ports, flashing, Bluetooth, firmware, updates", []string{
		"internal/infrastructure/serial", "internal/infrastructure/flash", "internal/infrastructure/ble",
		"internal/infrastructure/firmware", "internal/infrastructure/boarddesk", "internal/infrastructure/update",
	}},
	{"files", "state files, config.json, paths, the log, the books on disk, the shared feed (SQLite)", []string{
		"internal/infrastructure/filestore", "internal/infrastructure/feeddb", "internal/infrastructure/resultsfs", "internal/infrastructure/configfile", "internal/infrastructure/paths",
		"internal/infrastructure/logfile", "internal/infrastructure/hats", "internal/infrastructure/pets",
		"internal/infrastructure/limits", "internal/infrastructure/cpuguard", "internal/infrastructure/accounts",
	}},
	{"this computer", "certificates, processes, the service, autostart, the terminal command", []string{
		"internal/infrastructure/pki", "internal/infrastructure/proc", "internal/infrastructure/service",
		"internal/infrastructure/autostart", "internal/infrastructure/clilink", "internal/infrastructure/testguard",
	}},
	{"demo", "the demo deck's adapters", []string{
		"internal/infrastructure/memory", "internal/infrastructure/scripted", "internal/infrastructure/demo",
		"internal/infrastructure/sim",
	}},

	{"app/listeners", "builds the three listeners' handlers", []string{"internal/app/listeners"}},
	{"app", "the composition root: builds every adapter and service, runs them", []string{"internal/app"}},
	{"cmd/agentctl", "the CLI and serve, which hands the flags to app", []string{"cmd/agentctl"}},
	{"cmd tools", "generators run by hand: gentokens, archdiagram", []string{"cmd/gentokens", "cmd/archdiagram"}},
}

// groupOf names a package's box.
func groupOf(p string) string {
	for _, g := range groups {
		if withinAny(p, g.prefixes) {
			return g.name
		}
	}
	parts := strings.Split(p, "/")
	switch {
	case len(parts) >= 3 && parts[0] == "internal":
		return strings.Join(parts[1:3], "/")
	case len(parts) >= 2:
		return strings.Join(parts[:2], "/")
	}
	return p
}

// The boxes of the layer view. Infrastructure is split in two, since the
// transports have a rule of their own.
const (
	viewDomain     = "domain"
	viewApp        = "application"
	viewAdapters   = "adapters"
	viewTransports = "transports"
	viewRoot       = "app and cmd"
)

var views = []string{viewRoot, viewTransports, viewAdapters, viewApp, viewDomain}

// viewOf gives a package's box in the layer view.
func viewOf(p string) string {
	switch layerOf(p) {
	case domain:
		return viewDomain
	case application:
		return viewApp
	case infrastructure:
		if withinAny(p, transports) {
			return viewTransports
		}
		return viewAdapters
	case app:
		return viewRoot
	}
	return ""
}

// sample is a made-up package in each box of the layer view, to ask rule
// which imports between boxes are allowed. Two transports are different
// ones: a transport may import its own packages but never another
// transport.
var sample = map[string][2]string{ // from, to
	viewDomain:     {"internal/domain/x", "internal/domain/y"},
	viewApp:        {"internal/application/x", "internal/application/y"},
	viewAdapters:   {"internal/infrastructure/x", "internal/infrastructure/y"},
	viewTransports: {transports[0] + "/x", transports[1]},
	viewRoot:       {"internal/app/x", "internal/app"},
}

// allowed says whether a package in box from may import one in box to.
func allowed(from, to string) bool {
	return rule(sample[from][0], sample[to][1], true) == ""
}

// Diagram draws the backend at root (the folder with go.mod) as Markdown
// with Mermaid: the layers and what each may import, then the packages
// collapsed into groups and the imports between them.
func Diagram(root string) ([]byte, error) {
	pkgs, err := load(root)
	if err != nil {
		return nil, err
	}
	local := map[string]bool{}
	for _, p := range pkgs {
		local[p.path] = true
	}
	type edge struct{ from, to string }
	viewEdges := map[edge]bool{}
	broken := map[edge]bool{}
	groupEdges := map[edge]bool{}
	members := map[string][]string{}
	var unlayered []string
	for _, p := range pkgs {
		if withinAny(p.path, skipped) {
			continue
		}
		if layerOf(p.path) == 0 {
			unlayered = append(unlayered, p.path)
			continue
		}
		g := groupOf(p.path)
		members[g] = append(members[g], p.path)
		for _, imp := range p.imports {
			if !local[imp] || withinAny(imp, skipped) || layerOf(imp) == 0 {
				continue
			}
			if rule(p.path, imp, true) != "" {
				broken[edge{viewOf(p.path), viewOf(imp)}] = true
			}
			if v, w := viewOf(p.path), viewOf(imp); v != w {
				viewEdges[edge{v, w}] = true
			}
			if h := groupOf(imp); h != g {
				groupEdges[edge{g, h}] = true
			}
		}
	}

	var b bytes.Buffer
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	w("# Backend layers and dependencies\n\n")
	w("<!-- Generated by archdiagram from the code and backend/internal/archtest/layers.go; do not edit.\n")
	w("     Run: %s -->\n\n", DiagramCommand)
	w("Generated from the backend's imports (non-test Go files) and the layer table that\n")
	w("`internal/archtest` checks, so it shows the code as it is. A test fails when this page and the code\n")
	w("differ; to bring it up to date, run `%s`. The rules are in [architecture.md](../architecture.md#the-import-rule).\n\n", DiagramCommand)

	w("## The layers\n\n")
	w("A solid arrow is an import the code has; a dotted one is allowed but not used. Arrows inside a box\n")
	w("are not drawn. A transport (HTTP, MCP, Deck Link, Telegram) may import its own packages, never\n")
	w("another transport, and only Deck Link imports `linkpb`.\n\n")
	w("```mermaid\nflowchart TD\n")
	for _, v := range views {
		w("  %s[\"%s\"]\n", nodeID("v", v), viewLabel(v))
	}
	for _, f := range views {
		for _, t := range views {
			if f == t {
				continue
			}
			e := edge{f, t}
			switch {
			case broken[e]:
				w("  %s ==>|breaks a rule| %s\n", nodeID("v", f), nodeID("v", t))
			case viewEdges[e]:
				w("  %s --> %s\n", nodeID("v", f), nodeID("v", t))
			case allowed(f, t):
				w("  %s -.-> %s\n", nodeID("v", f), nodeID("v", t))
			}
		}
	}
	w("```\n\n")

	names := make([]string, 0, len(members))
	for g := range members {
		names = append(names, g)
	}
	sort.Slice(names, func(i, j int) bool { return groupRank(names[i]) < groupRank(names[j]) })
	imports := map[string][]string{}
	for e := range groupEdges {
		imports[e.from] = append(imports[e.from], e.to)
	}
	for g := range imports {
		sort.Slice(imports[g], func(i, j int) bool { return groupRank(imports[g][i]) < groupRank(imports[g][j]) })
	}
	layerOfGroup := func(g string) layer { return layerOf(members[g][0]) }

	w("## Each layer, in groups\n\n")
	w("One diagram per layer, from the outside in. Each box is a group of packages (the table at the end\n")
	w("says which); the other layers are one box each. An arrow means at least one package in the first\n")
	w("box imports one in the second.\n\n")
	for _, l := range []layer{app, infrastructure, application, domain} {
		w("### %s\n\n```mermaid\nflowchart LR\n", l)
		w("  subgraph %s[\"%s\"]\n", nodeID("l", l.String()), l)
		for _, g := range names {
			if layerOfGroup(g) == l {
				w("    %s[\"%s\"]\n", nodeID("g", g), g)
			}
		}
		w("  end\n")
		var others []layer
		var lines []string
		seen := map[string]bool{}
		for _, g := range names {
			if layerOfGroup(g) != l {
				continue
			}
			for _, h := range imports[g] {
				to := nodeID("g", h)
				if hl := layerOfGroup(h); hl != l {
					to = nodeID("o", hl.String())
					if !slices.Contains(others, hl) {
						others = append(others, hl)
					}
				}
				line := fmt.Sprintf("  %s --> %s\n", nodeID("g", g), to)
				if !seen[line] {
					seen[line] = true
					lines = append(lines, line)
				}
			}
		}
		slices.Sort(others)
		slices.Reverse(others)
		for _, o := range others {
			w("  %s[\"%s\"]\n", nodeID("o", o.String()), o)
		}
		for _, line := range lines {
			w("%s", line)
		}
		w("```\n\n")
	}

	w("## The groups\n\n| group | layer | what | packages | imports |\n|---|---|---|---|---|\n")
	for _, g := range names {
		about := ""
		for _, gr := range groups {
			if gr.name == g {
				about = gr.about
			}
		}
		w("| %s | %s | %s | %s | %s |\n", g, layerOfGroup(g), about, packageList(members[g]), strings.Join(imports[g], ", "))
	}
	if len(unlayered) > 0 {
		w("\nPackages with no layer (archtest fails until they move): %s\n", strings.Join(unlayered, ", "))
	}
	return b.Bytes(), nil
}

// packageList names a group's packages inside their layer. A long list
// gives a folder with more than two packages as the folder and a count.
func packageList(pkgs []string) string {
	short := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		short = append(short, strings.TrimPrefix(strings.TrimPrefix(p, "internal/"), layerOf(p).String()+"/"))
	}
	if len(short) > 24 {
		parent := func(p string) string { return filepath.ToSlash(filepath.Dir(p)) }
		count := map[string]int{}
		for _, p := range short {
			count[parent(p)]++
		}
		var cut []string
		done := map[string]bool{}
		for _, p := range short {
			d := parent(p)
			switch {
			case count[d] <= 2:
				cut = append(cut, p)
			case !done[d]:
				cut = append(cut, fmt.Sprintf("%s/... (%d)", d, count[d]))
				done[d] = true
			}
		}
		short = cut
	}
	return "`" + strings.Join(short, "`, `") + "`"
}

// DiagramFile is Diagram for the backend at root, with the path to write it
// to (DiagramPath under the repository, root's parent).
func DiagramFile(root string) (string, []byte, error) {
	out, err := Diagram(root)
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(root, "..", filepath.FromSlash(DiagramPath)), out, nil
}

// groupRank orders the boxes: the groups as listed, then the others by name.
func groupRank(g string) string {
	i := slices.IndexFunc(groups, func(gr group) bool { return gr.name == g })
	if i < 0 {
		return fmt.Sprintf("1 %s", g)
	}
	return fmt.Sprintf("0 %03d", i)
}

func viewLabel(v string) string {
	switch v {
	case viewDomain:
		return "domain: the rules"
	case viewApp:
		return "application: bus, services, ports, read models"
	case viewAdapters:
		return "infrastructure: adapters"
	case viewTransports:
		return "infrastructure: transports (httpserver, mcp, decklink, telegram)"
	case viewRoot:
		return "app and cmd: the composition root, the CLI"
	}
	return v
}

// nodeID makes a Mermaid id from a name: letters and digits only.
func nodeID(prefix, name string) string {
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteByte('_')
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
