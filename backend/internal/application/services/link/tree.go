package link

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Graph is who each agent is linked with, among the agents on (a link with
// an agent that isn't on is left out).
func Graph(all []links.Pair, on map[string]model.Agent) map[string][]string {
	g := map[string][]string{}
	for _, l := range all {
		if _, ok := on[l[0]]; !ok {
			continue
		}
		if _, ok := on[l[1]]; !ok {
			continue
		}
		g[l[0]] = append(g[l[0]], l[1])
		g[l[1]] = append(g[l[1]], l[0])
	}
	return g
}

// ByRank sorts ids highest rank first, then by id.
func ByRank(ids []string, on map[string]model.Agent) []string {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b string) int {
		if c := cmp.Compare(on[b].Rank, on[a].Rank); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return out
}

// Tops is every agent with no link to a higher rank, highest rank first.
func Tops(g map[string][]string, on map[string]model.Agent) []string {
	var out []string
	for id, a := range on {
		top := true
		for _, o := range g[id] {
			if _, ok := on[o]; ok && on[o].Rank > a.Rank {
				top = false
				break
			}
		}
		if top {
			out = append(out, id)
		}
	}
	return ByRank(out, on)
}

// Tree writes the tree below each of roots: each agent's links of lower
// rank, all the way down (ranks fall at every step, so it ends). An agent
// reached a second time is named, not repeated. One root also lists the
// agents linked with it at the same or a higher rank.
func Tree(roots []string, g map[string][]string, on map[string]model.Agent, now time.Time) string {
	var b strings.Builder
	seen := map[string]bool{}
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		b.WriteString(strings.Repeat("  ", depth))
		if seen[id] {
			fmt.Fprintf(&b, "%s (again)\n", id)
			return
		}
		seen[id] = true
		b.WriteString(treeLine(on[id], now) + "\n")
		for _, o := range ByRank(g[id], on) {
			if _, ok := on[o]; ok && on[o].Rank < on[id].Rank {
				walk(o, depth+1)
			}
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	switch {
	case len(roots) == 0:
		return "(no agents)\n"
	case len(roots) > 1:
		return b.String()
	case len(seen) == 1:
		b.WriteString("  (nobody below)\n")
	}
	var conn []string
	for _, o := range ByRank(g[roots[0]], on) {
		if _, ok := on[o]; ok && on[o].Rank >= on[roots[0]].Rank {
			conn = append(conn, treeLine(on[o], now))
		}
	}
	if len(conn) > 0 {
		b.WriteString("connected, same or higher rank:\n")
		for _, l := range conn {
			b.WriteString("  " + l + "\n")
		}
	}
	return b.String()
}

func treeLine(a model.Agent, now time.Time) string {
	l := fmt.Sprintf("%s %q %s rank %d", a.ID, a.Title, a.Status, a.Rank)
	if a.Status == model.Waiting && !a.StatusSince.IsZero() {
		l += " waited " + now.Sub(a.StatusSince).Round(time.Minute).String()
	}
	if a.Stuck {
		l += " stuck"
	}
	return l
}
