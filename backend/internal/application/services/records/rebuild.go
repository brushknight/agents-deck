package records

import (
	"encoding/json"
	"log"
	"path/filepath"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// OwnFolders says which folders this machine may write again as its own
// (RebuildOwn): a folder on this computer (IsDir), never "/" nor the home
// folder itself, and either under the home folder (Home) or one of its
// projects.json kept before the feed (Listed, in full).
type OwnFolders struct {
	IsDir  func(string) bool
	Home   string
	Listed map[string]bool
}

func (o OwnFolders) own(folder string) bool {
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || folder == string(filepath.Separator) {
		return false
	}
	home := filepath.Clean(o.Home)
	if o.Home != "" && folder == home { // the home folder itself: never
		return false
	}
	if o.IsDir == nil || !o.IsDir(folder) {
		return false
	}
	if o.Listed[folder] {
		return true
	}
	return o.Home != "" && home != string(filepath.Separator) && strings.HasPrefix(folder, home+string(filepath.Separator))
}

// RebuildOwn is the hook for the entries in this machine's name (me) kept
// from before the feed knew where entries were made, whose meaning depends
// on who wrote them (feed.OnLegacy). Maybe this machine's, maybe forged in
// its name by another machine while no one checked. Those stay unsealed,
// so the other machines leave them out. What this machine can tell is its
// own from what it holds itself is written again, fresh and sealed, which
// supersedes them:
//
//   - a project folder me:<folder> that folders says is its own;
//   - a map tile of one of its agents that its own positions.json (spots,
//     by local id) still has at the same place.
//
// The rest stays unsealed, and is told again at the next start.
func RebuildOwn(f Feed, me string, folders OwnFolders, spots map[string]agentmap.Spot) func([]replica.Entry) {
	return func(legacy []replica.Entry) {
		var ops []feed.Op
		for _, e := range legacy {
			switch {
			case e.Collection == CollProjects && e.Kind == replica.SetAdd && strings.HasSuffix(e.Key, "/folders"):
				m, folder, ok := strings.Cut(e.Elem, ":")
				if ok && m == me && folders.own(folder) {
					ops = append(ops, feed.AddOp(CollProjects, e.Key, e.Elem))
				}
			case e.Collection == CollMap && e.Kind == replica.Register:
				g, ok := strings.CutPrefix(e.Key, spotPrefix)
				id, m, own := strings.Cut(g, "@")
				if !ok || !own || m != me {
					continue
				}
				var s agentmap.Spot
				if local, there := spots[id]; there && json.Unmarshal(e.Value, &s) == nil && s == local {
					ops = append(ops, feed.PutOp(CollMap, e.Key, s))
				}
			}
		}
		if len(ops) == 0 {
			return
		}
		if err := f.Do(ops...); err != nil {
			log.Printf("records: this machine's own records were not written again sealed: %v", err)
			return
		}
		log.Printf("records: %d of this machine's own records written again, sealed", len(ops))
	}
}
