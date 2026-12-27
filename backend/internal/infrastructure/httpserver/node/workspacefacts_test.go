package node

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A machine that refuses this machine's feed shows in WorkspaceFacts with
// its answer, and goes once a batch goes through again.
func TestWorkspaceFactsFeedRefused(t *testing.T) {
	m, _ := feedSender(t, http.StatusBadRequest)
	m.Version = "0.8.0"
	if f := m.WorkspaceFacts(); len(f.Peers) != 1 || !f.Peers[0].FeedRefused.IsZero() {
		t.Fatalf("before any push: %+v", f.Peers)
	}
	_, _ = m.pushFeed(context.Background(), "attic")
	f := m.WorkspaceFacts()
	p := f.Peers[0]
	if p.Machine != "attic" || p.FeedRefused.IsZero() || p.FeedNone || p.FeedRefusedWhy == "" {
		t.Fatalf("after a 400: %+v", p)
	}
	if f.Version != "0.8.0" || f.Leaving || p.HalfJoined {
		t.Errorf("facts: %+v", f)
	}
}

// No feed key, a join that didn't finish, and a leave that didn't finish.
func TestWorkspaceFactsStuckStates(t *testing.T) {
	m, _ := feedSender(t, http.StatusOK)
	if !m.WorkspaceFacts().NoFeedKey {
		t.Error("a feed without a sealer: NoFeedKey not set")
	}
	joined := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if err := m.put(Machine{Name: "loft", Address: "192.0.2.7:7341", Joined: joined}); err != nil { // no certificate: half joined
		t.Fatal(err)
	}
	f := m.WorkspaceFacts()
	if len(f.Peers) != 2 || f.Peers[1].Machine != "loft" || !f.Peers[1].HalfJoined || !f.Peers[1].Joined.Equal(joined) || f.Peers[0].HalfJoined {
		t.Errorf("peers: %+v", f.Peers)
	}
	if f.Leaving {
		t.Error("Leaving before any leave")
	}
	if err := os.WriteFile(filepath.Join(m.stateDir(), leftFile), []byte(`{"cas":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !m.WorkspaceFacts().Leaving {
		t.Error("left.json with machines still listed: Leaving not set")
	}
}

// The last failed try to join an introduced member is kept until one works.
func TestWorkspaceFactsJoinError(t *testing.T) {
	m := &Manager{Name: "studio"}
	m.noteJoinErr("loft", errors.New("nothing answers at 192.0.2.9:7341"))
	if e := m.joinErrs["loft"]; e.why != "nothing answers at 192.0.2.9:7341" || e.at.IsZero() {
		t.Fatalf("noted: %+v", e)
	}
	m.noteJoinErr("loft", nil)
	if _, ok := m.joinErrs["loft"]; ok {
		t.Error("a join that worked left its error")
	}
}
