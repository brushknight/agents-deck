package records_test

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// Random writes on 4 copies, with resend-on-loss: after the mesh the link
// goes quiet (no ping-pong) and the copies are the same.
func TestRecheckRandomConvergenceQuiet(t *testing.T) {
	seeds := int64(8) // 200 ran clean once; each seed opens 4 feed files
	if testing.Short() {
		seeds = 3
	}
	for seed := int64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { randomQuiet(t, seed) })
	}
}

func randomQuiet(t *testing.T, seed int64) {
	r := rand.New(rand.NewSource(seed))
	const n = 4
	nodes := make([]*rnode, n)
	for i := range nodes {
		name := fmt.Sprintf("m%d", i)
		w := &wall{t: start.Add(time.Duration(r.Intn(5000)) * time.Millisecond)}
		db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
		must(t, err)
		f, err := feed.New(db, clock.New(name, w.now), w.now)
		must(t, err)
		sealed(f, name)
		t.Cleanup(func() { _ = f.Close() })
		nodes[i] = &rnode{name, w, f}
	}
	push := func(from, to *rnode, dup bool) int {
		b, err := from.f.Next(to.name)
		must(t, err)
		have, err := to.f.Apply(from.name, b)
		must(t, err)
		if dup {
			_, err = to.f.Apply(from.name, b)
			must(t, err)
		}
		must(t, from.f.Ack(to.name, b.Epoch, have))
		return len(b.Entries)
	}
	part := make([]int, n)
	for step := 0; step < 300; step++ {
		if r.Intn(40) == 0 {
			for i := range part {
				part[i] = r.Intn(2)
			}
		}
		i := r.Intn(n)
		nd := nodes[i]
		nd.w.step(time.Duration(r.Intn(300)) * time.Millisecond)
		switch r.Intn(3) {
		case 0:
			key := fmt.Sprintf("spot/g%d@m%d", r.Intn(3), r.Intn(n))
			var op feed.Op
			switch r.Intn(5) {
			case 0:
				op = feed.DeleteOp(records.CollMap, key)
			case 1:
				op = feed.PutOp(records.CollMap, key, agentmap.Spot{X: float64(r.Intn(9)), Hand: true})
			case 2:
				op = feed.PutOp(records.CollMap, key, agentmap.Spot{X: float64(r.Intn(9)), Laid: true})
			default:
				op = feed.PutOp(records.CollMap, key, agentmap.Spot{X: float64(r.Intn(9)), Y: float64(step)})
			}
			must(t, nd.f.Do(op))
		default:
			j := r.Intn(n)
			if j != i && part[i] == part[j] {
				push(nd, nodes[j], r.Intn(4) == 0)
			}
		}
	}
	quiet := false
	for round := 0; round < 20 && !quiet; round++ {
		sent := 0
		for _, x := range nodes {
			for _, y := range nodes {
				if x != y {
					for range 50 {
						k := push(x, y, false)
						sent += k
						if k == 0 {
							break
						}
					}
				}
			}
		}
		quiet = sent == 0
	}
	if !quiet {
		t.Fatal("the link never went quiet after 20 mesh rounds")
	}
	want, _ := nodes[0].f.ListStamped(records.CollMap)
	for _, x := range nodes[1:] {
		got, _ := x.f.ListStamped(records.CollMap)
		if len(got) != len(want) {
			t.Fatalf("%s has %d registers, m0 %d", x.name, len(got), len(want))
		}
		for k, v := range want {
			g, ok := got[k]
			if !ok || g.Stamp != v.Stamp || string(g.Value) != string(v.Value) {
				t.Fatalf("%s %s: %s %v, m0 %s %v", x.name, k, g.Value, g.Stamp, v.Value, v.Stamp)
			}
		}
	}
}

// R2: a spot whose agent is gone without Positions.Remove (a hand-started
// session or Codex thread: Store.Remove skips Removed for External ones)
// goes with Re-arrange all on its own machine: arrange keeps only other
// machines' agents' unlisted spots, else these would stay for good, unseen,
// leaving their cells empty.
func TestRecheckStaleOwnSpotStaysForever(t *testing.T) {
	a, _ := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	must(t, a.pos.Place([]agentmap.Agent{{ID: "gone01", Project: "warden"}, {ID: "k3f9a2", Project: "warden"}}))
	stale := a.pos.Spots()["gone01"]
	// gone01 leaves the deck (External: no Remove). Re-arrange all.
	must(t, a.pos.Apply(agentmap.Move{Arrange: true, All: true}, []agentmap.Agent{{ID: "k3f9a2", Project: "warden"}, {ID: "m7q2xd", Project: "warden"}}))
	sp := a.pos.Spots()
	if s, ok := sp["gone01"]; ok {
		t.Errorf("Re-arrange all on its own machine kept a gone agent's spot %+v (was %+v); laid out: k3f9a2 %+v, m7q2xd %+v", s, stale, sp["k3f9a2"], sp["m7q2xd"])
	}
}
