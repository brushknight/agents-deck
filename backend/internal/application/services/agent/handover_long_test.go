package agent

// Long moves: the export holds while the transfer runs, however long it
// takes; each way an export ends is said as it happened; the agent stays
// on the board of the machine it leaves until the move ends.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// testClock is a clock a test moves on.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// packedExport starts an export of k3f9a2 for studio on m and waits for
// its archive.
func packedExport(t *testing.T, m *Moves) {
	t.Helper()
	studio := studioMachine()
	if _, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: studio}); err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		mf, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Again: true, Archive: true, Caller: studio})
		if err == nil && !mf.Packing {
			return
		}
		if i > 2000 {
			t.Fatalf("never packed: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
}

// A slow transfer: each read comes 6 minutes after the last, 30 minutes
// in all, past the 10 minutes an export holds without a call. It holds.
// 11 minutes without a call ends it, and the refusal says so.
func TestSlowMoveDoesntExpire(t *testing.T) {
	clock := &testClock{now: time.Unix(1_800_000_000, 0)}
	sm := &hoMover{}
	m := NewMoves(func() MoveParts { return MoveParts{Mover: sm, Files: &sizedFiles{files: 1, bytes: 6}, Now: clock.Now} })
	packedExport(t, m)
	read := func() error {
		_, err := m.Read(context.Background(), agenthandover.ReadCommand{AgentID: "k3f9a2", Caller: studioMachine()})
		return err
	}
	for i := 0; i < 5; i++ {
		clock.add(6 * time.Minute)
		if err := read(); err != nil {
			t.Fatalf("read %d, %d minutes in: %v", i, 6*(i+1), err)
		}
	}
	clock.add(11 * time.Minute)
	err := read()
	if err == nil || !strings.Contains(err.Error(), "expired: studio sent no call for it in 10m0s") {
		t.Fatalf("after 11 quiet minutes: %v", err)
	}
	// It stays on the board, as the same agent, resumable.
	if e := sm.ends(); len(e) != 1 || e[0] {
		t.Errorf("move ends told: %v", e)
	}
}

// A machine that asks "again" every 5 minutes and never finishes: the
// export still ends 6 hours after it was asked for, with its archive
// and the agent's moving mark, and the refusal says why.
func TestExportEndsAfterSixHours(t *testing.T) {
	clock := &testClock{now: time.Unix(1_800_000_000, 0)}
	sm := &hoMover{}
	m := NewMoves(func() MoveParts { return MoveParts{Mover: sm, Files: &sizedFiles{files: 1, bytes: 6}, Now: clock.Now} })
	packedExport(t, m)
	again := func() error {
		_, err := m.Export(context.Background(), agenthandover.ExportCommand{AgentID: "k3f9a2", Again: true, Archive: true, Caller: studioMachine()})
		return err
	}
	for gone := time.Duration(0); gone+5*time.Minute <= exportMax; {
		clock.add(5 * time.Minute)
		gone += 5 * time.Minute
		if err := again(); err != nil {
			t.Fatalf("again, %v in: %v", gone, err)
		}
	}
	clock.add(5 * time.Minute)
	err := again()
	if err == nil || !strings.Contains(err.Error(), "expired: ran over its time") {
		t.Fatalf("past 6 hours: %v", err)
	}
	if e := sm.ends(); len(e) != 1 || e[0] {
		t.Errorf("move ends told: %v", e)
	}
	m.mu.Lock()
	_, held := m.exported["k3f9a2"]
	m.mu.Unlock()
	if held {
		t.Error("the export is still held")
	}
}

// The machine the agent leaves restarts in the middle of the move: it no
// longer holds the export and refuses the read with a plain 409. The
// refusal here doesn't promise the agent stays there; it says where to
// look.
func TestLeavingDeckRestartsMidMove(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 100}
	hf := &sizedFiles{free: 40 << 30}
	hf.fetch = true
	here, src, _, _ := planPair(sf, hf, nil)
	here.parts = func(p func() MoveParts) func() MoveParts {
		return func() MoveParts {
			mp := p()
			remote := mp.Remote
			mp.Remote = func(ctx context.Context, c access.Caller, id, rest string, body []byte) (string, int, []byte, error) {
				if rest == "handover/read" { // a restart: nothing held, nothing remembered
					src.mu.Lock()
					src.exported, src.ended = map[string]exported{}, map[string]string{}
					src.mu.Unlock()
				}
				return remote(ctx, c, id, rest, body)
			}
			return mp
		}
	}(here.parts)
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "check agentctl ls on attic for k3f9a2@a") || strings.Contains(err.Error(), "stays on") {
		t.Fatalf("said: %v", err)
	}
}

// The agent taken off the board (or resumed) in the middle of a move: the
// export ends with what happened, and the machine asking is told with 410
// so it doesn't say the agent stays there.
func TestExportEndsWithWhatHappened(t *testing.T) {
	var ended []string
	var mu sync.Mutex
	sm := &goneMover{hoMover: &hoMover{}}
	m := NewMoves(func() MoveParts {
		return MoveParts{Mover: sm, Files: &sizedFiles{files: 1, bytes: 6}, Ended: func(_, _ string, _, _ int64, why string) {
			mu.Lock()
			ended = append(ended, why)
			mu.Unlock()
		}}
	})
	packedExport(t, m)
	sm.gone = true
	for i := 0; i < 2; i++ { // the read that finds it, and a later one
		_, err := m.Read(context.Background(), agenthandover.ReadCommand{AgentID: "k3f9a2", Caller: studioMachine()})
		var r *apperrors.Refusal
		if !errors.As(err, &r) || r.Status != 410 || !strings.Contains(err.Error(), "ended here: the agent was taken off this deck") {
			t.Fatalf("read %d after: %v", i, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ended) != 1 || ended[0] != "ended: the agent was taken off this deck" {
		t.Errorf("ended: %v", ended)
	}
}

type goneMover struct {
	*hoMover
	gone bool
}

func (m *goneMover) StillEnded(string) (bool, string) {
	if m.gone {
		return false, "the agent was taken off this deck"
	}
	return true, ""
}

// While this machine unpacks and starts the agent (no reads), it keeps
// the other machine's export: 18 minutes of writing, the move still lands.
func TestMoveKeepsTheExportWhileItUnpacks(t *testing.T) {

	clock := &testClock{now: time.Unix(1_800_000_000, 0)}
	sf := &sizedFiles{files: 2, bytes: 100}
	hf := &sizedFiles{}
	hf.fetch = true
	hf.writing = make(chan struct{})
	here, src, hm, sm := planPair(sf, hf, nil)
	here.keepAlive = time.Millisecond
	src.parts = func(p func() MoveParts) func() MoveParts {
		return func() MoveParts { mp := p(); mp.Now = clock.Now; return mp }
	}(src.parts)
	type result struct {
		res Moved
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := hoHere(here, "/w/shop")
		done <- result{res, err}
	}()
	<-hf.writing // fetched; now unpacking
	for i := 0; i < 3; i++ {
		before := exportUntil(src)
		clock.add(6 * time.Minute)
		for exportUntil(src) == before { // a keep-alive came
			time.Sleep(time.Millisecond)
		}
	}
	hf.writing <- struct{}{}
	r := <-done
	if r.err != nil || r.res.Left != "" || hm.arrived != 1 || len(sm.dismissed) != 1 {
		t.Fatalf("%+v %v", r.res, r.err)
	}
	if e := sm.ends(); len(e) != 1 || !e[0] {
		t.Errorf("move ends told: %v", e)
	}
	if p := here.Progress(); len(p) != 0 {
		t.Errorf("progress left: %+v", p)
	}
}

func exportUntil(m *Moves) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.exported["k3f9a2"].until
}

// The move says how far it has got while it runs.
func TestMoveProgress(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 100}
	hf := &sizedFiles{}
	hf.fetch = true
	hf.writing = make(chan struct{})
	here, _, _, _ := planPair(sf, hf, nil)
	done := make(chan error, 1)
	go func() { _, err := hoHere(here, "/w/shop"); done <- err }()
	<-hf.writing
	p := here.Progress()
	if len(p) != 1 || p[0].Agent != "k3f9a2@a" || p[0].From != "attic" || p[0].Total != hoArchive.Size || p[0].Sent != int64(len("secret")) {
		t.Errorf("progress: %+v", p)
	}
	hf.writing <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A second move of the same agent, refused at once, leaves the first
// move's progress as it was.
func TestSecondMoveKeepsTheFirstsProgress(t *testing.T) {
	m := NewMoves(func() MoveParts { return MoveParts{} })
	first, second := m.stepper("k3f9a2@a"), m.stepper("k3f9a2@a")
	first(func(g *Progress) { g.Step, g.Sent = stepSending, 40 })
	second(func(g *Progress) { g.Step = stepAsking })
	second(nil)
	if p := m.Progress(); len(p) != 1 || p[0].Sent != 40 || p[0].Step != stepSending {
		t.Fatalf("progress: %+v", p)
	}
}

// The machine the agent leaves is busy sending parts (503) for the first
// asks: this machine asks again after a short wait, and the move lands.
func TestBusyReadsAreAskedAgain(t *testing.T) {
	sf := &sizedFiles{files: 2, bytes: 100}
	hf := &sizedFiles{free: 40 << 30}
	hf.fetch = true
	here, _, hm, _ := planPair(sf, hf, nil)
	var busy atomic.Int32
	here.parts = func(p func() MoveParts) func() MoveParts {
		return func() MoveParts {
			mp := p()
			remote := mp.Remote
			mp.Remote = func(ctx context.Context, c access.Caller, id, rest string, body []byte) (string, int, []byte, error) {
				if rest == "handover/read" && busy.Add(1) <= 3 {
					return "attic", 503, []byte(`{"error":"attic is sending as many parts as it can now"}`), nil
				}
				return remote(ctx, c, id, rest, body)
			}
			return mp
		}
	}(here.parts)
	if _, err := hoHere(here, "/w/shop"); err != nil || hm.arrived != 1 {
		t.Fatalf("arrived %d: %v", hm.arrived, err)
	}
	if busy.Load() < 4 {
		t.Errorf("reads: %d", busy.Load())
	}
}
