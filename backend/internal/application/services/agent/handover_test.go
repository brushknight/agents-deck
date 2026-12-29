package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

const hoSession = "0f6c1e2a-1111-2222-3333-444455556666"

// hoMover is a Mover ended until resumed, with sessions and busy
// folders as set.
type hoMover struct {
	fakeMover
	resumed   bool
	sessions  map[string]bool
	busy      string
	arriveErr error
	arrived   int
	stopped   int
	emu       sync.Mutex
	moveEnds  []bool // MoveEnded, each handed or not
}

func (m *hoMover) StopForMove(string, string) error { m.stopped++; return nil }
func (m *hoMover) MoveEnded(_ string, handed bool) {
	m.emu.Lock()
	defer m.emu.Unlock()
	m.moveEnds = append(m.moveEnds, handed)
}
func (m *hoMover) ends() []bool {
	m.emu.Lock()
	defer m.emu.Unlock()
	return append([]bool(nil), m.moveEnds...)
}

func (m *hoMover) Leaving(string) (controller.Leaving, error) {
	return controller.Leaving{SessionID: hoSession, Transcript: "/p/x/" + hoSession + ".jsonl", ProjectsDir: "/p", Cwd: "/w/shop"}, nil
}
func (m *hoMover) StillEnded(string) (bool, string) {
	return !m.resumed, "the agent was resumed or restarted here"
}
func (m *hoMover) HasSession(s string) bool                { return m.sessions[s] }
func (m *hoMover) Busy(f string) bool                      { return f == m.busy }
func (m *hoMover) ArriveIn(string) (string, string, error) { return "/q", "", nil }
func (m *hoMover) Arrive(controller.Arriving) (string, error) {
	m.arrived++
	return "n3w1d0", m.arriveErr
}

// hoFiles writes nothing, and says which write ran and what was undone.
type hoFiles struct {
	fakeSessionFiles
	back, plain, undone, kept int
	fetch                     bool          // Write fetches the first part
	writing                   chan struct{} // Write says it runs, then waits for the go
}

// hoArchive is an archive as a manifest names it.
var hoArchive = handover.Archive{Size: 30, SHA256: strings.Repeat("c", 64)}

func (f *hoFiles) Write(_ string, _ string, _ handover.Manifest, fetch func(int64) ([]byte, error)) (string, error) {
	f.plain++
	if f.fetch {
		if _, err := fetch(0); err != nil {
			return "", err
		}
	}
	if f.writing != nil {
		f.writing <- struct{}{}
		<-f.writing
	}
	return "/q/t.jsonl", nil
}
func (f *hoFiles) WriteBack(string, string, handover.Manifest, func(int64) ([]byte, error)) (string, error) {
	f.back++
	return "/q/t.jsonl", nil
}
func (f *hoFiles) Undo(string, string, string) error { f.undone++; return nil }
func (f *hoFiles) Keep(string, string, string) error { f.kept++; return nil }

type hoAway map[string]bool

func (a hoAway) Mark(s, m string)     { a[s+" "+m] = true }
func (a hoAway) Was(s, m string) bool { return a[s+" "+m] }
func (a hoAway) Clear(s string) {
	for k := range a {
		if strings.HasPrefix(k, s+" ") {
			delete(a, k)
		}
	}
}

// hoPair: studio asks, attic gives; the link is a direct call into
// attic's Moves, as studio's machine.
func hoPair(t *testing.T) (here *Moves, src *Moves, hm, sm *hoMover, hf *hoFiles, away hoAway) {
	return hoPairWith(t, nil)
}

// hoHook answers a call to attic in its place (ok), for the agent id
// there and the call (handover/export, read, done).
type hoHook func(id, rest string, body []byte) (code int, out []byte, ok bool)

// hoPairWith is hoPair, with hook answering some calls in attic's place.
func hoPairWith(t *testing.T, hook hoHook) (here *Moves, src *Moves, hm, sm *hoMover, hf *hoFiles, away hoAway) {
	sm, hm = &hoMover{}, &hoMover{sessions: map[string]bool{}}
	hf, away = &hoFiles{}, hoAway{}
	now := time.Unix(1_800_000_000, 0)
	src = NewMoves(func() MoveParts { return MoveParts{Mover: sm, Files: &hoFiles{}, Now: func() time.Time { return now }} })
	studio := access.Caller{Kind: access.KindDevice, Name: "studio", Scope: access.Admin, Via: access.Network, FromMachine: true}
	remote := func(ctx context.Context, _ access.Caller, id string, rest string, body []byte) (string, int, []byte, error) {
		if hook != nil {
			if code, out, ok := hook(id, rest, body); ok {
				return "attic", code, out, nil
			}
		}
		var out any
		var err error
		switch rest {
		case "handover/plan":
			out, err = src.PlanExport(ctx, agenthandover.PlanCommand{AgentID: "k3f9a2", Caller: studio})
		case "handover/export":
			var in struct{ Force, Again, Archive bool }
			_ = json.Unmarshal(body, &in)
			out, err = src.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Force: in.Force, Again: in.Again, Archive: in.Archive, Caller: studio})
		case "handover/read":
			out, err = src.Read(ctx, agenthandover.ReadCommand{AgentID: "k3f9a2", Caller: studio})
		case "handover/done":
			var in struct{ Cancel bool }
			_ = json.Unmarshal(body, &in)
			out, err = src.Done(ctx, agenthandover.DoneCommand{AgentID: "k3f9a2", Cancel: in.Cancel, Caller: studio})
		}
		if err != nil {
			return "attic", 409, []byte(`{"error":"` + err.Error() + `"}`), nil
		}
		b, _ := json.Marshal(out)
		return "attic", 200, b, nil
	}
	here = NewMoves(func() MoveParts {
		return MoveParts{Mover: hm, Files: hf, Remote: remote, Away: away, Now: func() time.Time { return now }}
	})
	return
}

func hoHere(m *Moves, folder string) (Moved, error) {
	return m.Here(context.Background(), agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folder,
		Caller: access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)})
}

// No folder and no confirmation, or a folder an agent here works in:
// refused before the other machine stops anything.
func TestHandoverFolderChecks(t *testing.T) {
	here, _, hm, sm, _, _ := hoPair(t)
	if _, err := hoHere(here, ""); err == nil || !strings.Contains(err.Error(), "which folder") {
		t.Fatalf("no folder: %v", err)
	}
	hm.busy = "/w/shop"
	if _, err := hoHere(here, "/w/shop"); err == nil || !strings.Contains(err.Error(), "working in") {
		t.Fatalf("busy folder: %v", err)
	}
	if len(sm.dismissed) != 0 || hm.arrived != 0 {
		t.Fatal("something moved")
	}
}

// Claude doesn't start here: the files written are taken out, and the
// other machine drops its export, so the agent can be handed over again.
func TestHandoverUndoneWhenArriveFails(t *testing.T) {
	here, _, hm, sm, hf, _ := hoPair(t)
	hm.arriveErr = errors.New("no claude")
	if _, err := hoHere(here, "/w/shop"); err == nil {
		t.Fatal("passed")
	}
	if hf.undone != 1 || len(sm.dismissed) != 0 {
		t.Fatalf("undone %d, dismissed %v", hf.undone, sm.dismissed)
	}
	hm.arriveErr = nil
	if res, err := hoHere(here, "/w/shop"); err != nil || res.ID != "n3w1d0" || len(sm.dismissed) != 1 {
		t.Fatalf("again: %+v %v, dismissed %v", res, err, sm.dismissed)
	}
}

// A session an agent here holds isn't written over; one this machine
// handed away and no longer holds comes back over its old copy.
func TestHandoverBack(t *testing.T) {
	here, _, hm, _, hf, away := hoPair(t)
	hm.sessions[hoSession] = true
	if _, err := hoHere(here, "/w/shop"); err == nil || !strings.Contains(err.Error(), "holds this conversation") {
		t.Fatalf("held here: %v", err)
	}
	delete(hm.sessions, hoSession)
	away.Mark(hoSession, "cellar") // handed to another machine: not back from attic over the copy
	if _, err := hoHere(here, "/w/shop"); err != nil {
		t.Fatal(err)
	}
	if hf.back != 0 || hf.plain != 1 {
		t.Fatalf("back from a machine it didn't go to: back %d plain %d", hf.back, hf.plain)
	}
	away.Mark(hoSession, "attic")
	if _, err := hoHere(here, "/w/shop"); err != nil {
		t.Fatal(err)
	}
	if hf.back != 1 || hf.plain != 1 || away.Was(hoSession, "attic") || away.Was(hoSession, "cellar") {
		t.Fatalf("back %d plain %d kept %d away %v", hf.back, hf.plain, hf.kept, away)
	}
}

// Resumed on the machine it left, the export is gone: no read, no done.
func TestHandoverExportGoneWhenResumed(t *testing.T) {
	_, src, _, sm, _, _ := hoPair(t)
	studio := access.Caller{Kind: access.KindDevice, Name: "studio", Scope: access.Admin, Via: access.Network, FromMachine: true}
	ctx := context.Background()
	if _, err := src.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: studio}); err != nil {
		t.Fatal(err)
	}
	sm.resumed = true
	if _, err := src.Done(ctx, agenthandover.DoneCommand{AgentID: "k3f9a2", Caller: studio}); err == nil {
		t.Error("done after it was resumed")
	}
	if _, err := src.Read(ctx, agenthandover.ReadCommand{AgentID: "k3f9a2", Caller: studio}); err == nil {
		t.Error("read after it was resumed")
	}
	if len(sm.dismissed) != 0 {
		t.Error("dismissed")
	}
}
