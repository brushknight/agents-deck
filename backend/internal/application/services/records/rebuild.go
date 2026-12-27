package records

import (
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strings"
	"time"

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
// The rest stays unsealed, and is told again at the next start. A write
// that fails is the error; RetryRebuild tries again.
func RebuildOwn(f Feed, me string, folders OwnFolders, spots map[string]agentmap.Spot) func([]replica.Entry) error {
	return func(legacy []replica.Entry) error {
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
			return nil
		}
		if err := f.Do(ops...); err != nil {
			log.Printf("records: this machine's own records were not written again sealed: %v", err)
			return err
		}
		log.Printf("records: %d of this machine's own records written again, sealed", len(ops))
		return nil
	}
}

// RebuildRetry is how long RetryRebuild waits after a failed write of
// RebuildOwn, doubling each time, at most RebuildTries writes in all.
// Until then the records stay unsealed (the other machines leave them
// out), so a write that failed for a moment (a busy disk) isn't left
// until the next start.
var (
	RebuildRetry = 5 * time.Second
	RebuildTries = 6
)

// RetryRebuild tries RebuildOwn again after its first write failed, until
// ctx ends. Each try starts over from the feed as it is then (legacy:
// feed.Legacy) and from what this machine holds then (rebuild reads
// positions.json again): what was written over meanwhile (a tile moved,
// a folder taken out, the workspace reset) is no longer legacy, and is
// never written back.
func RetryRebuild(ctx context.Context, legacy func() ([]replica.Entry, error), rebuild func([]replica.Entry) error) {
	wait := RebuildRetry
	for try := 2; try <= RebuildTries; try++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait *= 2
		l, err := legacy()
		if err == nil {
			if err = rebuild(l); err == nil {
				return
			}
		}
		if try == RebuildTries {
			log.Printf("records: this machine's own records were not written again sealed after %d tries (the next start tries again): %v", try, err)
		}
	}
}
