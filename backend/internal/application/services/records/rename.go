package records

import (
	"slices"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
)

// Renamed is what Rename moved to the machine's new name.
type Renamed struct {
	Folders int
	Links   int
	Spots   int
}

// Rename moves this machine's own records from its old name to its new
// one, in one go: every project folder it added under old (old:<folder>)
// is added again as new:<folder> and the old one removed, every link with
// an end <id>@old gets <id>@new instead, and every map tile spot/<id>@old
// becomes spot/<id>@new. Call it with the feed on the machine's new clock
// (stamps name the new name), before anything else writes. Records other
// machines added under old are left: they aren't this machine's.
func Rename(f Feed, old, new string) (Renamed, error) {
	var out Renamed
	if old == "" || new == "" || old == new {
		return out, nil
	}
	var ops []feed.Op

	// Project folders: every folder set, the ids of live projects and of
	// aliases alike.
	regs, err := f.List(CollProjects)
	if err != nil {
		return out, err
	}
	ids := map[string]bool{}
	for key := range regs {
		if a, ok := strings.CutPrefix(key, "alias/"); ok {
			ids[a] = true
			continue
		}
		if id, _, ok := strings.Cut(key, "/"); ok && id != "" {
			ids[id] = true
		}
	}
	for id := range ids {
		key := projectKey(id, "folders")
		ms, err := f.MembersBy(CollProjects, key)
		if err != nil {
			return out, err
		}
		for _, m := range ms {
			folder, ok := strings.CutPrefix(m.Elem, old+":")
			if !ok || folder == "" || !slices.Contains(m.By, old) {
				continue
			}
			ops = append(ops,
				feed.AddOp(CollProjects, key, folderElem(new, folder)),
				feed.RemoveOp(CollProjects, key, m.Elem))
			out.Folders++
		}
	}

	// Links.
	move := func(id string) (string, bool) {
		if a, ok := strings.CutSuffix(id, "@"+old); ok {
			return a + "@" + new, true
		}
		return id, false
	}
	pairs, err := f.Members(CollLinks, linksKey)
	if err != nil {
		return out, err
	}
	for _, e := range pairs {
		a, b, ok := strings.Cut(e, " ")
		if !ok {
			continue
		}
		na, ma := move(a)
		nb, mb := move(b)
		if !ma && !mb {
			continue
		}
		if nb < na {
			na, nb = nb, na
		}
		ops = append(ops,
			feed.AddOp(CollLinks, linksKey, na+" "+nb),
			feed.RemoveOp(CollLinks, linksKey, e))
		out.Links++
	}

	// Map tiles.
	spots, err := f.List(CollMap)
	if err != nil {
		return out, err
	}
	for key, raw := range spots {
		g, ok := strings.CutPrefix(key, spotPrefix)
		if !ok {
			continue
		}
		if ng, moved := move(g); moved {
			ops = append(ops,
				feed.PutOp(CollMap, spotPrefix+ng, raw),
				feed.DeleteOp(CollMap, key))
			out.Spots++
		}
	}
	if len(ops) == 0 {
		return out, nil
	}
	return out, f.Do(ops...)
}
