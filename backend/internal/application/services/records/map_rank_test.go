package records_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/application/services/records"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// oldMerge has the feed merge as a build before af369e92 did (stamp only)
// while fn runs.
func oldMerge(fn func()) {
	replica.RankBy(records.CollMap, func(replica.Entry) int { return 0 })
	defer replica.RankBy(records.CollMap, records.SpotRankP6C)
	fn()
}

// P1: a peer on the earlier build (stamp-only merge) keeps a later
// auto-placement over a hand tile. Once it is upgraded, nothing sends the
// hand tile again, so the two machines disagree for good.
func TestP6CUpgradeLeavesMachinesApart(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	hand := agentmap.Spot{X: -3300, Y: 12, Hand: true, Project: "warden"}
	must(t, a.f.Do(feed.PutOp(records.CollMap, "spot/k3f9a2@studio", hand)))
	b.w.step(time.Minute)
	auto := agentmap.Spot{X: 2940, Y: 1068, Project: "warden"} // attic's map, rank 0
	must(t, b.f.Do(feed.PutOp(records.CollMap, "spot/k3f9a2@studio", auto)))

	oldMerge(func() { send(t, a, b) }) // attic is still the old build
	send(t, b, a)                      // studio is the new one

	// attic upgrades; the link runs as usual.
	sync2(t, a, b)
	la, _ := a.f.List(records.CollMap)
	lb, _ := b.f.List(records.CollMap)
	if string(la["spot/k3f9a2@studio"]) != string(lb["spot/k3f9a2@studio"]) {
		t.Errorf("not converged after the upgrade: studio %s, attic %s", la["spot/k3f9a2@studio"], lb["spot/k3f9a2@studio"])
	}
}

// P2: the reported install. studio already ran the earlier build when
// attic's feed arrived: attic's later spots (map-laid, with a project)
// replaced studio's hand tiles in studio's own copy. The new build never
// brings the hand tiles back: no entry anywhere still has them, and
// RestoreHand leaves a spot with a project.
func TestP6CDamagedInstallNotRepaired(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	hand := agentmap.Spot{X: -3300, Y: 12, Hand: true, Project: "warden"}
	old := oldPositions(t, 1, map[string]agentmap.Spot{"k3f9a2": hand})
	since := a.w.now()
	_, _, err := a.posRec.Import(old)
	must(t, err)
	b.w.step(time.Minute)
	must(t, b.f.Do(feed.PutOp(records.CollMap, "spot/k3f9a2@studio", agentmap.Spot{X: 2940, Y: 1068, Project: "warden"})))
	oldMerge(func() { sync2(t, a, b) }) // what happened on the install

	// Upgrade: the new build runs on both.
	n, err := a.posRec.RestoreHand(old, since)
	must(t, err)
	sync2(t, a, b)
	if got := a.pos.Spots()["k3f9a2"]; got != hand {
		t.Errorf("studio's hand tile after the upgrade: %+v (RestoreHand put back %d), want %+v", got, n, hand)
	}
}

// P3: Tidy up on studio while studio's deck doesn't list one of attic's
// agents yet (the feed brought the spot first) removes that spot at rank 2.
// attic's own map places it again, but that write loses to the tombstone on
// every machine: the agent has no tile on the feed until someone drags it
// or tidies again. Before af369e92 attic's later placement won.
func TestP6CTidyUpTombstoneBlocksPlacement(t *testing.T) {
	a, b := newMachine(t, "studio", "attic"), newMachine(t, "attic", "studio")
	must(t, b.pos.Place([]agentmap.Agent{{ID: "c3po00", Project: "garden"}}))
	sync2(t, a, b)
	if _, ok := a.pos.Spots()["c3po00@a"]; !ok {
		t.Fatal("studio has no spot for attic's agent")
	}
	a.w.step(time.Minute)
	must(t, a.pos.Apply(agentmap.Move{Arrange: true}, []agentmap.Agent{{ID: "k3f9a2", Project: "warden"}}))
	sync2(t, a, b)
	b.w.step(time.Minute)
	must(t, b.pos.Place([]agentmap.Agent{{ID: "c3po00", Project: "garden"}})) // attic: its agent is still there
	sync2(t, a, b)
	la, _ := a.f.List(records.CollMap)
	lb, _ := b.f.List(records.CollMap)
	if la["spot/c3po00@attic"] == nil || lb["spot/c3po00@attic"] == nil {
		t.Errorf("attic's live agent has no tile on the feed: studio %s, attic %s (attic's map shows %+v)",
			la["spot/c3po00@attic"], lb["spot/c3po00@attic"], b.pos.Spots()["c3po00"])
	}
}

// Randomized convergence of the rank-then-stamp rule: N copies, random
// writes (hand, laid, auto by owner or not, removes), random partial
// delivery with duplicates and partitions, then a full mesh. The copies
// end up the same, the stamps included.
func TestP6CRandomConvergence(t *testing.T) {
	seeds := int64(8) // 200 ran clean once (about 6 minutes); each seed opens 4 feed files
	if testing.Short() {
		seeds = 3
	}
	for seed := int64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { randomRun(t, seed) })
	}
}

type rnode struct {
	name string
	w    *wall
	f    *feed.Service
}

func randomRun(t *testing.T, seed int64) {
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
	push := func(from, to *rnode, dup bool) {
		b, err := from.f.Next(to.name)
		must(t, err)
		have, err := to.f.Apply(from.name, b)
		must(t, err)
		if dup {
			_, err = to.f.Apply(from.name, b)
			must(t, err)
		}
		must(t, from.f.Ack(to.name, b.Epoch, have))
	}
	part := make([]int, n) // partition id per node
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
		case 0: // a write
			owner := r.Intn(n)
			key := fmt.Sprintf("spot/g%d@m%d", r.Intn(3), owner)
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
		default: // a delivery
			j := r.Intn(n)
			if j != i && part[i] == part[j] {
				push(nd, nodes[j], r.Intn(4) == 0)
			}
		}
	}
	for range n + 2 {
		for _, x := range nodes {
			for _, y := range nodes {
				if x != y {
					for range 50 {
						push(x, y, false)
					}
				}
			}
		}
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
	_ = json.Valid
}

// The earlier build's placement at start, for an agent whose project it
// could read: its own machine wrote the tile after the import, not by
// hand, with the same project, somewhere else. Within StartWindow it is
// put back; the same write half an hour later is a Re-arrange all and
// stays.
func TestRestoreHandAtStartWhateverTheProject(t *testing.T) {
	for _, c := range []struct {
		after time.Duration
		back  bool
	}{{time.Minute, true}, {30 * time.Minute, false}} {
		a := newMachine(t, "studio", "attic")
		hand := agentmap.Spot{X: -900, Y: 276, Hand: true, Project: "lens"}
		old := oldPositions(t, 1, map[string]agentmap.Spot{"q7lens": hand})
		since := a.w.now()
		_, _, err := a.posRec.Import(old)
		must(t, err)
		a.w.step(c.after)
		moved := agentmap.Spot{X: -1188, Y: 12, Project: "lens"}
		oldMerge(func() { // the earlier build: before tiles were ranked
			must(t, a.f.Do(feed.PutOp(records.CollMap, "spot/q7lens@studio", moved)))
		})
		n, err := a.posRec.RestoreHand(old, since)
		must(t, err)
		must(t, a.posRec.Reload())
		want := moved
		if c.back {
			want = hand
		}
		if got := a.pos.Spots()["q7lens"]; got != want {
			t.Errorf("written %v after the import: %+v (put back %d), want %+v", c.after, got, n, want)
		}
	}
}
