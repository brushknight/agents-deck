package agent

// An export belongs to the machine that asked for it.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// The machine asking asks again at once while an archive is packed.
func init() { packPoll, readBusyWait = time.Millisecond, time.Millisecond }

type fakeMover struct {
	dismissed []string
	landing   Landing
}

func (m *fakeMover) Land(f string) (func(), bool) { return m.landing.Hold(f) }

func (m *fakeMover) Leaving(string) (controller.Leaving, error) {
	return controller.Leaving{SessionID: "0f6c1e2a-aaaa", Transcript: "/p/x/0f6c1e2a-aaaa.jsonl", ProjectsDir: "/p", Cwd: "/w/shop"}, nil
}
func (m *fakeMover) StopForMove(string, string) error           { return nil }
func (m *fakeMover) MoveEnded(string, bool)                     {}
func (m *fakeMover) ArriveIn(string) (string, string, error)    { return "", "", nil }
func (m *fakeMover) Arrive(controller.Arriving) (string, error) { return "", nil }
func (m *fakeMover) StillEnded(string) (bool, string)           { return true, "" }
func (m *fakeMover) HasSession(string) bool                     { return false }
func (m *fakeMover) Busy(string) bool                           { return false }
func (m *fakeMover) FolderKey(f string) string                  { return f }
func (m *fakeMover) Dismiss(id string) error                    { m.dismissed = append(m.dismissed, id); return nil }

type fakeSessionFiles struct{}

func (fakeSessionFiles) Size(string, string, string) (int, int64, int64, error) { return 1, 6, 30, nil }
func (fakeSessionFiles) Pack(context.Context, string, string, string, string) (string, handover.Packed, error) {
	return "/a/handover-1.tar.gz", handover.Packed{Files: 1, Bytes: 6, Archive: handover.Archive{Size: 30, SHA256: strings.Repeat("c", 64)}}, nil
}
func (fakeSessionFiles) ReadArchive(string, int64, int) ([]byte, error) { return []byte("secret"), nil }
func (fakeSessionFiles) DropArchive(string)                             {}
func (fakeSessionFiles) Free(string) (int64, error)                     { return 100 << 30, nil }
func (fakeSessionFiles) Write(string, string, handover.Manifest, func(int64) ([]byte, error)) (string, error) {
	return "", nil
}
func (fakeSessionFiles) WriteBack(string, string, handover.Manifest, func(int64) ([]byte, error)) (string, error) {
	return "", nil
}
func (fakeSessionFiles) Undo(string, string, string) error { return nil }
func (fakeSessionFiles) Keep(string, string, string) error { return nil }

func handoverMachine(name string) access.Caller {
	return access.Caller{Kind: access.KindDevice, Name: name, Scope: access.Admin, Via: access.Network, FromMachine: true}
}

// The export studio asked for is readable, and can be finished, by
// another machine of the workspace (attic): nothing ties the export to
// the machine that asked for it.
func TestExportReadByAnotherMachine(t *testing.T) {
	mv := &fakeMover{}
	now := time.Unix(1_800_000_000, 0)
	m := NewMoves(func() MoveParts {
		return MoveParts{Mover: mv, Files: fakeSessionFiles{}, Now: func() time.Time { return now }}
	})
	ctx := context.Background()
	if _, err := m.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: handoverMachine("studio")}); err != nil {
		t.Fatal(err)
	}
	ch, err := m.Read(ctx, agenthandover.ReadCommand{AgentID: "k3f9a2", Caller: handoverMachine("attic")})
	if err == nil {
		t.Errorf("BUG: attic read studio's export: %q", ch.Data)
	}
	if _, err := m.Done(ctx, agenthandover.DoneCommand{AgentID: "k3f9a2", Caller: handoverMachine("attic")}); err == nil {
		t.Errorf("BUG: attic finished studio's move; dismissed %v", mv.dismissed)
	}
}

// A second export of the same agent, while the first is still being
// read, is accepted: two machines can each resume the same conversation.
func TestSecondExportWhileTheFirstRuns(t *testing.T) {
	mv := &fakeMover{}
	m := NewMoves(func() MoveParts { return MoveParts{Mover: mv, Files: fakeSessionFiles{}, Now: time.Now} })
	ctx := context.Background()
	if _, err := m.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: handoverMachine("studio")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Archive: true, Caller: handoverMachine("attic")}); err == nil {
		t.Error("BUG: a second export of an agent already being moved was accepted")
	}
}
