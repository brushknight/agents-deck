package agent

// The busy check runs again right before git touches the folder.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
)

type rcMover struct {
	fakeMover
	mu      sync.Mutex
	running map[string]bool // folders with a live agent
}

func (m *rcMover) ArriveIn(string) (string, string, error) { return "/q", "", nil }
func (m *rcMover) Busy(f string) bool                      { m.mu.Lock(); defer m.mu.Unlock(); return m.running[f] }
func (m *rcMover) Arrive(a controller.Arriving) (string, error) {
	m.mu.Lock()
	m.running[a.Cwd] = true
	m.mu.Unlock()
	return "n3w1d0", nil
}

type rcFiles struct {
	fakeSessionFiles
	block map[string]chan struct{} // session -> released when it may finish
	in    map[string]chan struct{} // session -> closed when Write starts
}

func (f *rcFiles) Write(_ string, _ string, m handover.Manifest, _ func(int64) ([]byte, error)) (string, error) {
	close(f.in[m.SessionID])
	<-f.block[m.SessionID]
	return "/q/" + m.SessionID + ".jsonl", nil
}
func (f *rcFiles) Undo(string, string, string) error { return nil }
func (f *rcFiles) Keep(string, string, string) error { return nil }

type rcGit struct {
	mv          *rcMover
	mu          sync.Mutex
	underLiveAg []string
}

func (g *rcGit) State(context.Context, string) (handover.Work, error) { return handover.Work{}, nil }
func (g *rcGit) Sync(_ context.Context, folder string, w handover.Work, _ string) string {
	if g.mv.Busy(folder) {
		g.mu.Lock()
		g.underLiveAg = append(g.underLiveAg, w.Branch)
		g.mu.Unlock()
	}
	return "synced"
}

// Two handovers of different sessions into the same folder: the busy
// check runs before the transfer, so the second one's git switch runs in
// the folder where the first one's agent already works.
func TestBusyCheckedTooEarly(t *testing.T) {
	sum := strings.Repeat("a", 64)
	sess := map[string]string{"aaaa11": "0f6c1e2a-1111-0000-0000-000000000001", "bbbb22": "0f6c1e2a-2222-0000-0000-000000000002"}
	branch := map[string]string{"aaaa11": "first", "bbbb22": "second"}
	remote := func(_ context.Context, _ access.Caller, id, rest string, _ []byte) (string, int, []byte, error) {
		local := strings.SplitN(id, "@", 2)[0]
		switch rest {
		case "handover/plan":
			b, _ := json.Marshal(handover.Plan{SessionID: sess[local], Files: 1, Work: handover.Work{Branch: branch[local], Commit: strings.Repeat("b", 40)}})
			return "attic", 200, b, nil
		case "handover/export":
			b, _ := json.Marshal(handover.Manifest{SessionID: sess[local], Files: 1, Archive: handover.Archive{Size: 30, SHA256: sum},
				Work: handover.Work{Branch: branch[local], Commit: strings.Repeat("b", 40)}})
			return "attic", 200, b, nil
		}
		return "attic", 204, nil, nil
	}
	mv := &rcMover{running: map[string]bool{}}
	fs := &rcFiles{block: map[string]chan struct{}{}, in: map[string]chan struct{}{}}
	for _, s := range sess {
		fs.block[s], fs.in[s] = make(chan struct{}), make(chan struct{})
	}
	g := &rcGit{mv: mv}
	m := NewMoves(func() MoveParts { return MoveParts{Mover: mv, Files: fs, Work: g, Remote: remote} })
	here := func(id string) error {
		_, err := m.Here(context.Background(), agenthandover.MoveHereCommand{AgentID: id + "@a", Folder: "/w/shop",
			Caller: access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)})
		return err
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = here("aaaa11") }()
	<-fs.in[sess["aaaa11"]]
	go func() { defer wg.Done(); errs[1] = here("bbbb22") }()
	<-fs.in[sess["bbbb22"]] // both passed the busy check
	close(fs.block[sess["aaaa11"]])
	for !mv.Busy("/w/shop") { // the first agent runs in the folder now
	}
	close(fs.block[sess["bbbb22"]])
	wg.Wait()
	t.Logf("errors %v", errs)
	if len(g.underLiveAg) > 0 {
		t.Errorf("BUG: Sync of %v ran in /w/shop while an agent here already worked in it", g.underLiveAg)
	}
}
