package agent

// A move refuses what it can know before the other machine's Claude
// stops; disk held for moves arriving at once counts for all of them.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func studioMachine() access.Caller {
	return access.Caller{Kind: access.KindDevice, Name: "studio", Scope: access.Admin, Via: access.Network, FromMachine: true}
}

// A machine from before the archive asks without "archive": refused, and
// its Claude keeps running.
func TestExportFromAnOldMachineStopsNothing(t *testing.T) {
	sf := &sizedFiles{files: 1, bytes: 6}
	sm := &hoMover{}
	m := NewMoves(func() MoveParts { return MoveParts{Mover: sm, Files: sf} })
	_, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Caller: studioMachine()})
	if err == nil || !strings.Contains(err.Error(), "update agents deck on the machine it moves to") {
		t.Fatalf("said: %v", err)
	}
	if sm.stopped != 0 || sf.packed != 0 || len(m.exported) != 0 {
		t.Errorf("stopped %d, packed %d, exports %d", sm.stopped, sf.packed, len(m.exported))
	}
}

// Here refuses on the plan's refusals before it asks for the export: a
// move with yes and no plan first stops nothing there.
func TestHereRefusesBeforeTheExport(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 3 << 30}
	here, _, hm, sm := planPair(sf, &sizedFiles{free: 3 << 30}, unpushedGit{})
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "not enough free disk here") || !strings.Contains(err.Error(), "isn't all pushed") {
		t.Fatalf("said: %v", err)
	}
	if sm.stopped != 0 || sf.packed != 0 || hm.arrived != 0 {
		t.Errorf("stopped %d, packed %d, arrived %d", sm.stopped, sf.packed, hm.arrived)
	}
}

// Not enough disk on the machine the agent leaves to pack it: the plan
// says so, and the move is refused before its Claude stops.
func TestNoRoomToPackStopsNothing(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 4 << 30, free: 1 << 30} // estimate 512 MB, 1 GB free
	here, src, _, sm := planPair(sf, &sizedFiles{free: 40 << 30}, nil)
	pl := planOf(t, here, agenthandover.MoveHereCommand{})
	all := strings.Join(pl.Refused, "\n")
	if !strings.Contains(all, "attic: not enough free disk to pack the conversation there") || !strings.Contains(all, "1 GB is free") {
		t.Errorf("plan: %s", all)
	}
	if _, err := hoHere(here, "/w/shop"); err == nil || !strings.Contains(err.Error(), "to pack the conversation there") {
		t.Fatalf("move: %v", err)
	}
	// Asked directly, the machine it leaves refuses as well.
	_, err := src.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: studioMachine()})
	if err == nil || !strings.Contains(err.Error(), "to pack the conversation there") {
		t.Fatalf("export: %v", err)
	}
	if sm.stopped != 0 || sf.packed != 0 {
		t.Errorf("stopped %d, packed %d", sm.stopped, sf.packed)
	}
}

// Two moves arriving at once can't each pass on the same free disk.
func TestDiskHeldForMovesArriving(t *testing.T) {
	m := NewMoves(func() MoveParts { return MoveParts{} })
	release, err := m.reserve(2<<30, 4<<30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.reserve(2<<30, 4<<30); err == nil || !strings.Contains(err.Error(), "2 GB held for other handovers arriving here now") {
		t.Fatalf("second: %v", err)
	}
	// The plan counts what is held, too.
	here, _, _, _ := planPair(&sizedFiles{files: 1, bytes: 1 << 30}, &sizedFiles{free: 4 << 30}, nil)
	if _, err := here.reserve(2<<30, 4<<30); err != nil {
		t.Fatal(err)
	}
	pl := planOf(t, here, agenthandover.MoveHereCommand{})
	if all := strings.Join(pl.Refused, "\n"); !strings.Contains(all, "held for other handovers") {
		t.Errorf("plan: %s", all)
	}
	release()
	if r, err := m.reserve(2<<30, 4<<30); err != nil {
		t.Fatalf("after release: %v", err)
	} else {
		r()
	}
	if m.promised != 0 {
		t.Errorf("still held: %d", m.promised)
	}
}

// stealMover is a mover whose stop takes long enough that the export's
// hold ran out and another machine's export took its place.
type stealMover struct {
	*hoMover
	onStop func()
}

func (m *stealMover) StopForMove(id, to string) error {
	m.onStop()
	return m.hoMover.StopForMove(id, to)
}

// An export whose hold went while it was checked doesn't overwrite the
// export that took its place.
func TestExportKeepsAnotherMachinesEntry(t *testing.T) {
	sf := &sizedFiles{files: 1, bytes: 6}
	var m *Moves
	sm := &stealMover{hoMover: &hoMover{}}
	sm.onStop = func() {
		m.mu.Lock()
		m.seq++
		m.exported["k3f9a2"] = exported{tok: m.seq, by: "attic"}
		m.mu.Unlock()
	}
	m = NewMoves(func() MoveParts { return MoveParts{Mover: sm, Files: sf} })
	_, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: studioMachine()})
	if err == nil || !strings.Contains(err.Error(), "ran out of time") {
		t.Fatalf("said: %v", err)
	}
	m.mu.Lock()
	x := m.exported["k3f9a2"]
	m.mu.Unlock()
	if x.by != "attic" {
		t.Errorf("entry now %+v", x)
	}
}

// The machine an agent leaves is told once when its export ends, with
// how much of the archive was read.
func TestExportEndTold(t *testing.T) {
	type end struct {
		agent, by, outcome string
		sent, size         int64
	}
	var mu sync.Mutex
	var ends []end
	sf := &sizedFiles{files: 2, bytes: 100}
	hf := &sizedFiles{}
	hf.fetch = true
	here, src, _, _ := planPair(sf, hf, nil)
	src.parts = func(p func() MoveParts) func() MoveParts {
		return func() MoveParts {
			mp := p()
			mp.Ended = func(agent, by string, sent, size int64, outcome string) {
				mu.Lock()
				ends = append(ends, end{agent, by, outcome, sent, size})
				mu.Unlock()
			}
			return mp
		}
	}(src.parts)
	if _, err := hoHere(here, "/w/shop"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 || ends[0].outcome != "handed over" || ends[0].by != "studio" || ends[0].sent != int64(len("secret")) || ends[0].size != hoArchive.Size {
		t.Errorf("told %+v", ends)
	}
}
