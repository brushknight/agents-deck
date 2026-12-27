package records

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// RepairFolders writes this machine's folders on the feed in full: one
// kept as written ("~/dev/shop", "/src/blog/") by a version before own
// is rewritten as own has it, in the same order, so the first stays the
// one agents start in. Only folders this machine added are touched; the
// other machines' are theirs. It does nothing when every folder is in
// full already, so running it on every start is safe. It says how many
// folders it rewrote.
func (p *Projects) RepairFolders() (int, error) {
	if p.Home == "" {
		return 0, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	st, err := p.read()
	if err != nil {
		return 0, err
	}
	var ops []feed.Op
	fixed := 0
	for _, r := range st.recs {
		// Each set on its own (the project's and its aliases'): a folder
		// is removed from the set that holds it and added back there.
		for _, id := range append([]string{r.id}, r.aliases...) {
			members, err := p.feed.MembersBy(CollProjects, projectKey(id, "folders"))
			if err != nil {
				return 0, err
			}
			var mine []string
			bad := false
			for _, e := range members {
				m, f, ok := strings.Cut(e.Elem, ":")
				if !ok || m != p.me || !slices.Contains(e.By, p.me) {
					continue
				}
				mine = append(mine, f)
				if p.own(f) != f {
					bad = true
				}
			}
			if !bad {
				continue
			}
			key := projectKey(id, "folders")
			for _, f := range mine {
				ops = append(ops, feed.RemoveOp(CollProjects, key, folderElem(p.me, f)))
				if p.own(f) != f {
					fixed++
				}
			}
			for _, f := range p.ownFolders(mine) { // all again, in their order
				ops = append(ops, feed.AddOp(CollProjects, key, folderElem(p.me, f)))
			}
		}
	}
	if len(ops) == 0 {
		return 0, nil
	}
	if err := p.feed.Do(ops...); err != nil {
		return 0, err
	}
	p.invalidate()
	return fixed, nil
}

// Unusable words this machine's folders on the feed that the project list
// leaves out, naming each project: one that isn't a full path (a ~ this
// machine can't expand), and one that is no folder on this computer (it
// was moved or deleted, or a drive isn't there). "" when every folder can
// be used. Agents working in a folder left out are in no project, so the
// deck says so (doctor, GET /admin/v1/system) rather than hide it.
func (p *Projects) Unusable() string {
	st, err := p.read()
	if err != nil {
		return ""
	}
	var lines []string
	for _, r := range st.sorted() {
		seen := map[string]bool{}
		for _, e := range r.folders {
			m, f, ok := strings.Cut(e.Elem, ":")
			if !ok || f == "" || m != p.me || !slices.Contains(e.By, p.me) || seen[f] || p.isDir(f) {
				continue
			}
			seen[f] = true
			why := "is no folder on this computer"
			if !filepath.IsAbs(f) {
				why = "isn't a full path"
			}
			lines = append(lines, fmt.Sprintf("%s: %s %s", r.name, f, why))
		}
	}
	const shown = 5
	switch {
	case len(lines) == 0:
		return ""
	case len(lines) > shown:
		lines = append(lines[:shown], fmt.Sprintf("and %d more", len(lines)-shown))
	}
	return "project folders left out of the project list, so agents there are in no project: " + strings.Join(lines, "; ")
}
