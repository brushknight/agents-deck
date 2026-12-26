package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func TestMarkActive(t *testing.T) {
	t0 := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	e := &sessions.Entry{}
	if e.MarkActive(time.Time{}) || !e.A.LastActive.IsZero() {
		t.Fatal("a zero time must not count")
	}
	if !e.MarkActive(t0) || !e.A.LastActive.Equal(t0) {
		t.Fatal("first time")
	}
	if e.MarkActive(t0.Add(-time.Hour)) || !e.A.LastActive.Equal(t0) {
		t.Fatal("an older time must not move it back")
	}
	if e.MarkActiveStep(t0.Add(sessions.ActiveStep / 2)) {
		t.Fatal("a polled source moves it only in steps")
	}
	if !e.MarkActiveStep(t0.Add(sessions.ActiveStep)) || !e.A.LastActive.Equal(t0.Add(sessions.ActiveStep)) {
		t.Fatal("a full step counts")
	}
}

// The last-active time is saved with the agent and comes back after a
// restart (a crash keeps what the saver last wrote).
func TestLastActiveSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	at := time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)
	s := New(fileAt(path), "test", "0")
	s.Add(&sessions.Entry{A: model.Agent{ID: "abc123", Title: "notes", Tool: "shell"}})
	s.Update("abc123", func(e *sessions.Entry) bool { return e.MarkActive(at) })
	s.Flush()

	again := New(fileAt(path), "test", "0")
	again.Load()
	e, ok := again.Get("abc123")
	if !ok || !e.A.LastActive.Equal(at) {
		t.Fatalf("after restart: %v %v", ok, e.A.LastActive)
	}
	if a := snapshotOf(again).Agents[0]; !a.LastActive.Equal(at) {
		t.Fatalf("snapshot: %v", a.LastActive)
	}
}
