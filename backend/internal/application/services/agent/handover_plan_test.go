package agent

// The plan says every refusal it can know before anything stops; the
// archive is made while the machine asking waits, and goes when the
// export ends.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// sizedFiles is session files of a set size and free disk, which say
// which archives they made and dropped.
type sizedFiles struct {
	hoFiles
	files   int
	bytes   int64
	free    int64
	later   []int64 // free disk said first, before free
	packErr error
	packing chan struct{} // Pack waits for it, when set

	mu      sync.Mutex
	packed  int
	dropped []string
}

func (f *sizedFiles) Size(string, string, string) (int, int64, int64, error) {
	return f.files, f.bytes, f.bytes / 8, nil
}

// Free is the free disk set (none set: plenty), or the next of later,
// once each, when set.
func (f *sizedFiles) Free(string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.later) > 0 {
		n := f.later[0]
		f.later = f.later[1:]
		return n, nil
	}
	if f.free == 0 {
		return 100 << 30, nil
	}
	return f.free, nil
}
func (f *sizedFiles) Pack(ctx context.Context, _, _, _, _ string) (string, handover.Packed, error) {
	if f.packing != nil {
		select {
		case <-f.packing:
		case <-ctx.Done():
			return "", handover.Packed{}, ctx.Err()
		}
	}
	if f.packErr != nil {
		return "", handover.Packed{}, f.packErr
	}
	f.mu.Lock()
	f.packed++
	f.mu.Unlock()
	return "/a/handover-1.tar.gz", handover.Packed{Files: f.files, Bytes: f.bytes, Archive: hoArchive}, nil
}
func (f *sizedFiles) DropArchive(p string) {
	f.mu.Lock()
	f.dropped = append(f.dropped, p)
	f.mu.Unlock()
}
func (f *sizedFiles) drops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.dropped...)
}

type unpushedGit struct{}

func (unpushedGit) State(context.Context, string) (handover.Work, error) {
	return handover.Work{Branch: "feature/x", Commit: strings.Repeat("b", 40), Unpushed: "2 commits not pushed"}, nil
}
func (unpushedGit) Sync(context.Context, string, handover.Work, string) string { return "" }

// planPair: studio asks, attic gives, over files sf there and hf here.
func planPair(sf, hf *sizedFiles, git GitWork) (here, src *Moves, hm, sm *hoMover) {
	sm, hm = &hoMover{}, &hoMover{sessions: map[string]bool{}}
	src = NewMoves(func() MoveParts {
		return MoveParts{Mover: sm, Files: sf, Work: git, Project: func(string) string { return "shop" }}
	})
	studio := access.Caller{Kind: access.KindDevice, Name: "studio", Scope: access.Admin, Via: access.Network, FromMachine: true}
	remote := func(ctx context.Context, _ access.Caller, _ string, rest string, body []byte) (string, int, []byte, error) {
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
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			code := 409
			var r *apperrors.Refusal
			if errors.As(err, &r) {
				code = r.Status
			}
			return "attic", code, b, nil
		}
		b, _ := json.Marshal(out)
		return "attic", 200, b, nil
	}
	here = NewMoves(func() MoveParts {
		return MoveParts{Mover: hm, Files: hf, Remote: remote, Folder: func(p string) string {
			if p == "shop" {
				return "/w/shop"
			}
			return ""
		}}
	})
	return
}

func planOf(t *testing.T, m *Moves, c agenthandover.MoveHereCommand) Planned {
	t.Helper()
	c.AgentID, c.Plan = "k3f9a2@a", true
	c.Caller = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	pl, err := m.Plan(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// A clean plan: the folder here, the size, nothing refused, and nothing
// stopped on the other machine.
func TestPlanSaysTheMove(t *testing.T) {
	sf := &sizedFiles{files: 1191, bytes: 863 << 20}
	here, _, hm, sm := planPair(sf, &sizedFiles{free: 40 << 30}, nil)
	pl := planOf(t, here, agenthandover.MoveHereCommand{})
	if pl.From != "attic" || pl.Folder != "/w/shop" || pl.Files != 1191 || pl.Bytes != 863<<20 || pl.Estimate == 0 || pl.Free != 40<<30 || len(pl.Refused) != 0 {
		t.Fatalf("%+v", pl)
	}
	if len(sm.dismissed) != 0 || hm.arrived != 0 || sf.packed != 0 {
		t.Fatal("the plan moved something")
	}
}

// Every refusal known before the move is in the plan at once: too big,
// not enough disk here, work not pushed, a folder an agent here works in.
func TestPlanSaysEveryRefusal(t *testing.T) {
	sf := &sizedFiles{files: 1191, bytes: 5 << 30}
	here, _, hm, _ := planPair(sf, &sizedFiles{free: 2 << 30}, unpushedGit{})
	hm.busy = "/w/shop"
	pl := planOf(t, here, agenthandover.MoveHereCommand{})
	all := strings.Join(pl.Refused, "\n")
	for _, want := range []string{"5 GB in 1191 files", "at most 4 GB and 20000 files", "not enough free disk here", "6 GB", "2 GB is free",
		"isn't all pushed (2 commits not pushed)", "working in /w/shop"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in:\n%s", want, all)
		}
	}
	if len(pl.Refused) != 4 {
		t.Errorf("%d refusals:\n%s", len(pl.Refused), all)
	}
	// --force takes the unpushed one away; a folder given is checked.
	hm.busy = ""
	pl = planOf(t, here, agenthandover.MoveHereCommand{Force: true, Folder: "/w/other"})
	if pl.Folder != "/w/other" || len(pl.Refused) != 2 {
		t.Errorf("forced: %+v", pl)
	}
}

// The other machine out of reach or refusing is a refusal of the plan,
// with the checks here still said.
func TestPlanWhenTheOtherMachineRefuses(t *testing.T) {
	here, src, hm, _ := planPair(&sizedFiles{files: 1, bytes: 6}, &sizedFiles{free: 40 << 30}, nil)
	_ = src
	hm.busy = "/w/given"
	here.parts = func(p func() MoveParts) func() MoveParts {
		return func() MoveParts {
			mp := p()
			mp.Remote = func(context.Context, access.Caller, string, string, []byte) (string, int, []byte, error) {
				return "attic", 502, []byte(`{"error":"attic runs an older agents deck that can't do this for another machine: update it"}`), nil
			}
			return mp
		}
	}(here.parts)
	pl := planOf(t, here, agenthandover.MoveHereCommand{Folder: "/w/given"})
	all := strings.Join(pl.Refused, "\n")
	if !strings.Contains(all, "attic: attic runs an older agents deck") || !strings.Contains(all, "working in /w/given") {
		t.Errorf("%s", all)
	}
}

// The move waits while the archive is packed there, then fetches it; the
// archive goes when the move is done.
func TestHandoverWaitsForThePacking(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 100, packing: make(chan struct{})}
	hf := &sizedFiles{free: 40 << 30}
	hf.fetch = true
	here, _, hm, sm := planPair(sf, hf, nil)
	go func() { time.Sleep(20 * time.Millisecond); close(sf.packing) }()
	res, err := hoHere(here, "")
	if err == nil || !strings.Contains(err.Error(), "which folder") {
		t.Fatalf("no folder, no yes: %+v %v", res, err)
	}
	res, err = here.Here(context.Background(), agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Yes: true,
		Caller: access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)})
	if err != nil || res.ID != "n3w1d0" || hm.arrived != 1 || len(sm.dismissed) != 1 {
		t.Fatalf("%+v %v arrived %d dismissed %v", res, err, hm.arrived, sm.dismissed)
	}
	if d := sf.drops(); len(d) != 1 || d[0] != "/a/handover-1.tar.gz" {
		t.Errorf("archives dropped: %v", d)
	}
}

// Packing that fails there: the move is refused with why, the export is
// dropped, and the agent stays there, ended.
func TestHandoverPackingFails(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 100, packErr: errors.New("made-up: disk full")}
	here, src, hm, sm := planPair(sf, &sizedFiles{free: 40 << 30}, nil)
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "couldn't be packed: made-up: disk full") || !strings.Contains(err.Error(), "agentctl resume k3f9a2@a brings it back there") {
		t.Fatalf("said: %v", err)
	}
	if hm.arrived != 0 || len(sm.dismissed) != 0 {
		t.Fatal("moved")
	}
	src.mu.Lock()
	n := len(src.exported)
	src.mu.Unlock()
	if n != 0 {
		t.Error("the export stayed")
	}
}

// A move that fails after the archive was packed (no room here): the
// other machine is told, and its archive goes.
func TestHandoverNoRoomDropsTheArchive(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 3 << 30}
	// Room when the plan asks; the disk filled before the archive came.
	here, _, hm, sm := planPair(sf, &sizedFiles{free: 3 << 30, later: []int64{40 << 30}}, nil)
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "not enough free disk here") || !strings.Contains(err.Error(), "3 GB is free") {
		t.Fatalf("said: %v", err)
	}
	if hm.arrived != 0 || len(sm.dismissed) != 0 {
		t.Fatal("moved")
	}
	if d := sf.drops(); len(d) != 1 {
		t.Errorf("archives dropped: %v", d)
	}
}

// A conversation over the caps is refused there before its Claude stops.
func TestExportTooBigStopsNothing(t *testing.T) {
	sf := &sizedFiles{files: 20001, bytes: 6}
	here, _, _, sm := planPair(sf, &sizedFiles{free: 40 << 30}, nil)
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "20001 files") {
		t.Fatalf("said: %v", err)
	}
	if sm.stopped != 0 || sf.packed != 0 {
		t.Errorf("stopped %d, packed %d", sm.stopped, sf.packed)
	}
}

// An export no one asks about again goes, archive and all.
func TestUnclaimedExportExpires(t *testing.T) {
	sf := &sizedFiles{files: 1, bytes: 6}
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	m := NewMoves(func() MoveParts { return MoveParts{Mover: &hoMover{}, Files: sf, Now: clock} })
	m.expireEvery = time.Millisecond
	studio := access.Caller{Kind: access.KindDevice, Name: "studio", Scope: access.Admin, Via: access.Network, FromMachine: true}
	if _, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: studio}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if mf, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Again: true, Archive: true, Caller: studio}); err == nil && !mf.Packing {
			break
		}
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	now = now.Add(exportFor + time.Second)
	mu.Unlock()
	for i := 0; i < 1000 && len(sf.drops()) == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	if d := sf.drops(); len(d) != 1 {
		t.Errorf("archives dropped: %v", d)
	}
}
