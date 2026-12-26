package node

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
)

// sender is studio with attic as its one other machine, never reached
// (no link runs), on a clock the test moves.
func sender(t *testing.T) (*Manager, *time.Time) {
	t.Helper()
	m := &Manager{Name: "studio"}
	m.Dir = t.TempDir()
	m.Path = filepath.Join(m.Dir, "machines.json")
	if err := m.put(Machine{Name: "attic", Address: "192.0.2.20:7341"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 26, 14, 2, 0, 0, time.UTC)
	m.SetClock(func() time.Time { return now })
	return m, &now
}

// A call that may wait goes into the outbox; one that may not is refused
// with since when, and nothing of it is kept.
func TestForwardWhileAway(t *testing.T) {
	m, now := sender(t)
	m.lmu.Lock()
	m.peer("attic").awaySince = *now
	m.lmu.Unlock()
	queued := machines.Call{Method: "POST", Path: "/v1/agents/k3f9a2/prompt", Body: []byte(`{"text":"later","mode":"queue"}`)}
	if _, waiting, pos, err := m.Forward(context.Background(), "attic", queued, true); err != nil || waiting == nil || pos != 1 {
		t.Fatalf("may wait: %v %+v %d", err, waiting, pos)
	}
	answer := machines.Call{Method: "POST", Path: "/v1/agents/k3f9a2/answer", Body: []byte(`{"promptId":"p1","key":"1"}`)}
	_, waiting, _, err := m.Forward(context.Background(), "attic", answer, false)
	var away *machines.OutOfReach
	if !errors.As(err, &away) || away.Machine != "attic" || !away.Since.Equal(*now) || waiting != nil {
		t.Fatalf("may not wait: %v %+v", err, waiting)
	}
	if n := m.Pending("attic"); n != 1 {
		t.Fatalf("%d calls wait, want only the queued prompt", n)
	}
}

// A call waits 24 h at most: then it is taken out unsent, and its answer
// (504, why) is kept under its key for the caller.
func TestOutboxDropsCallsAfter24h(t *testing.T) {
	m, now := sender(t)
	old, err := m.Enqueue("attic", "local", "POST", "/v1/agents/k3f9a2/prompt", []byte(`{"text":"old","mode":"queue"}`))
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	fresh, err := m.Enqueue("attic", "local", "POST", "/v1/agents/k3f9a2/prompt", []byte(`{"text":"fresh","mode":"queue"}`))
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(23 * time.Hour) // old has waited 24 h, fresh 23 h
	if w := m.Waiting("attic"); len(w) != 2 {
		t.Fatalf("at 24 h: %d wait, want both", len(w))
	}
	*now = now.Add(time.Second)
	w := m.Waiting("attic")
	if len(w) != 1 || w[0].Key != fresh.Key {
		t.Fatalf("after 24 h: %+v, want only the fresh call", w)
	}
	a, ok := m.Result("attic", old.Key)
	if !ok || a.Code != http.StatusGatewayTimeout || !strings.Contains(string(a.Body), "attic was out of reach for 24 h, so this call was not sent") {
		t.Fatalf("answer: %+v %v", a, ok)
	}
}
