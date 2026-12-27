package records

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
)

// RebuildOwn is the hook for the first time this machine seals its writes
// (feed.OnFirstSeal). It is told the live entries in this machine's name
// (me) kept from before the feed knew where entries were made: maybe this
// machine's, maybe forged in its name by another machine while no one
// checked. Those stay unsealed, so the other machines leave them out. What
// this machine can tell is its own from what it holds itself is written
// again, fresh and sealed, which supersedes them:
//
//   - a project folder me:<folder> that is a folder on this computer
//     (isDir);
//   - a map tile of one of its agents that its own positions.json (spots,
//     by local id) still has at the same place.
//
// Anything else in its name from before stays unsealed: workspace settings
// and the rest are left to the next change.
func RebuildOwn(f Feed, me string, isDir func(string) bool, spots map[string]agentmap.Spot) func([]replica.Entry) {
	return func(legacy []replica.Entry) {
		var ops []feed.Op
		for _, e := range legacy {
			switch {
			case e.Collection == CollProjects && e.Kind == replica.SetAdd && strings.HasSuffix(e.Key, "/folders"):
				m, folder, ok := strings.Cut(e.Elem, ":")
				if ok && m == me && folder != "" && isDir != nil && isDir(folder) {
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
