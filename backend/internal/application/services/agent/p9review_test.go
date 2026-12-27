package agent

// P9 review proofs (package agent).

import (
	"context"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

type p9mover struct {
	dismissed []string
	landing   Landing
}

func (m *p9mover) Land(f string) (func(), bool) { return m.landing.Hold(f) }

func (m *p9mover) Leaving(string) (controller.Leaving, error) {
	return controller.Leaving{SessionID: "0f6c1e2a-aaaa", Transcript: "/p/x/0f6c1e2a-aaaa.jsonl", ProjectsDir: "/p", Cwd: "/w/shop"}, nil
}
func (m *p9mover) StopForMove(string) error                   { return nil }
func (m *p9mover) ArriveIn(string) (string, string, error)    { return "", "", nil }
func (m *p9mover) Arrive(controller.Arriving) (string, error) { return "", nil }
func (m *p9mover) StillEnded(string) bool                     { return true }
func (m *p9mover) HasSession(string) bool                     { return false }
func (m *p9mover) Busy(string) bool                           { return false }
func (m *p9mover) FolderKey(f string) string                  { return f }
func (m *p9mover) Dismiss(id string) error                    { m.dismissed = append(m.dismissed, id); return nil }

type p9files struct{}

func (p9files) List(string, string, string) ([]handover.File, error) {
	return []handover.File{{Path: "", Size: 6, SHA256: "x"}}, nil
}
func (p9files) Read(string, string, handover.File, int64) ([]byte, error) {
	return []byte("secret"), nil
}
func (p9files) Write(string, string, handover.Manifest, func(int, int64) ([]byte, error)) (string, error) {
	return "", nil
}
func (p9files) WriteBack(string, string, handover.Manifest, func(int, int64) ([]byte, error)) (string, error) {
	return "", nil
}
func (p9files) Undo(string, string, string) error { return nil }
func (p9files) Keep(string, string, string) error { return nil }

func p9machine(name string) access.Caller {
	return access.Caller{Kind: access.KindDevice, Name: name, Scope: access.Admin, Via: access.Network, FromMachine: true}
}

// The export studio asked for is readable, and can be finished, by
// another machine of the workspace (attic): nothing ties the export to
// the machine that asked for it.
func TestP9ExportReadByAnotherMachine(t *testing.T) {
	mv := &p9mover{}
	now := time.Unix(1_800_000_000, 0)
	m := NewMoves(func() MoveParts { return MoveParts{Mover: mv, Files: p9files{}, Now: func() time.Time { return now }} })
	ctx := context.Background()
	if _, err := m.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Caller: p9machine("studio")}); err != nil {
		t.Fatal(err)
	}
	ch, err := m.Read(ctx, agenthandover.ReadCommand{AgentID: "k3f9a2", File: 0, Caller: p9machine("attic")})
	if err == nil {
		t.Errorf("BUG: attic read studio's export: %q", ch.Data)
	}
	if _, err := m.Done(ctx, agenthandover.DoneCommand{AgentID: "k3f9a2", Caller: p9machine("attic")}); err == nil {
		t.Errorf("BUG: attic finished studio's move; dismissed %v", mv.dismissed)
	}
}

// A second export of the same agent, while the first is still being
// read, is accepted: two machines can each resume the same conversation.
func TestP9SecondExportWhileTheFirstRuns(t *testing.T) {
	mv := &p9mover{}
	m := NewMoves(func() MoveParts { return MoveParts{Mover: mv, Files: p9files{}, Now: time.Now} })
	ctx := context.Background()
	if _, err := m.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Caller: p9machine("studio")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Export(ctx, agenthandover.ExportCommand{AgentID: "k3f9a2", Caller: p9machine("attic")}); err == nil {
		t.Error("BUG: a second export of an agent already being moved was accepted")
	}
}
