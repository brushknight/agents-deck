package node

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

func TestMachineName(t *testing.T) {
	for in, want := range map[string]string{
		"studio.local":      "studio",
		"Attic-Server":      "attic-server",
		"box.home.example":  "box",
		"Sam's MacBook Pro": "sam-s-macbook-pro",
		"":                  "machine",
		"a-very-long-host-name-that-goes-on-and-on": "a-very-long-host-name-that-goes",
	} {
		got := MachineName(in)
		if got != want || devices.ValidName(got) != nil {
			t.Errorf("%q: got %q (valid: %v), want %q", in, got, devices.ValidName(got), want)
		}
	}
}

func TestParseCode(t *testing.T) {
	if s, fp, err := parseCode(" abcde-fghij-3d1f9a0c55e2b7a1 "); err != nil || s != "ABCDE-FGHIJ" || fp != "3D1F9A0C55E2B7A1" {
		t.Fatalf("%q %q %v", s, fp, err)
	}
	for _, bad := range []string{"", "hello", "ABCDE-FGHIJ-3D1F"} {
		if _, _, err := parseCode(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The clock is kept in the data folder: a manager started again on it
// makes later readings than the run before, though the wall clock stepped
// back an hour meanwhile.
func TestClockKeptAcrossARestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 26, 20, 0, 0, 0, time.UTC)
	m := &Manager{Name: "studio"}
	m.Dir = dir
	m.SetClock(func() time.Time { return now })
	var last clock.Timestamp
	for range 10 {
		last = m.HLC().Now()
	}
	if _, err := os.Stat(filepath.Join(dir, clockFile)); err != nil {
		t.Fatalf("not saved: %v", err)
	}
	m2 := &Manager{Name: "studio"}
	m2.Dir = dir
	back := now.Add(-time.Hour)
	m2.SetClock(func() time.Time { return back })
	if got := m2.HLC().Now(); !last.Before(got) {
		t.Fatalf("after the restart %v isn't after %v", got, last)
	}
}
