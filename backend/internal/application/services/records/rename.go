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
	Rules   int // placement rules (startOn, startByTag/*) that named an old name
}

// Rename moves this machine's own records from the names it had (from)
// to its new one, in one go: every project folder it added under an old
// name (old:<folder>) is added again as new:<folder> and the old one
// removed, every link with an end <id>@old gets <id>@new instead, and
// every map tile spot/<id>@old becomes spot/<id>@new; a placement rule
// that sends agents to an old name sends them to the new one. Call it with the
// feed on the machine's new clock (stamps name the new name), before
// anything else writes. Records other machines added under an old name
// are left: they aren't this machine's. A name with nothing under it is
// no error, so every name the machine may have had can be given.
func Rename(f Feed, from []string, new string) (Renamed, error) {
	out, _, err := rename(f, from, new)
	return out, err
}

// rename is Rename, and the keys of the placement rules it moved.
func rename(f Feed, from []string, new string) (Renamed, []string, error) {
	var out Renamed
	var ruleKeys []string
	olds := map[string]bool{}
	for _, o := range from {
		if o != "" && o != new {
			olds[o] = true
		}
	}
	if new == "" || len(olds) == 0 {
		return out, ruleKeys, nil
	}
	var ops []feed.Op

	// Project folders: every folder set, the ids of live projects and of
	// aliases alike.
	regs, err := f.List(CollProjects)
	if err != nil {
		return out, ruleKeys, err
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
			return out, ruleKeys, err
		}
		for _, m := range ms {
			old, folder, ok := strings.Cut(m.Elem, ":")
			if !ok || !olds[old] || folder == "" || !slices.Contains(m.By, old) {
				continue
			}
			if has(ms, folderElem(new, folder)) {
				ops = append(ops, feed.RemoveOp(CollProjects, key, m.Elem))
				out.Folders++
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
		if a, m, ok := strings.Cut(id, "@"); ok && olds[m] {
			return a + "@" + new, true
		}
		return id, false
	}
	pairs, err := f.Members(CollLinks, linksKey)
	if err != nil {
		return out, ruleKeys, err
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
		return out, ruleKeys, err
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

	// Placement rules that send agents to an old name.
	rules, keys, err := placementRuleOps(f, func(m string) bool { return olds[m] }, new)
	if err != nil {
		return out, ruleKeys, err
	}
	ops = append(ops, rules...)
	out.Rules, ruleKeys = len(keys), keys
	if len(ops) == 0 {
		return out, ruleKeys, nil
	}
	return out, ruleKeys, f.Do(ops...)
}
