package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/panes"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/attach"
)

// attic narrows studio to view while studio types: the stream ends within
// a couple of seconds, and keys sent after reach nothing.
func TestAttachNarrowedScopeCuts(t *testing.T) {
	_, b, _, _, pane, local := attachPair(t)
	v, code, msg := open(t, local, "k3f9a2@a", rule.Type, 80, 24)
	if v == nil || !v.hello.Typing {
		t.Fatalf("open: %d %s", code, msg)
	}
	v.screen("a screen", func(panes.Screen) bool { return true })
	if err := b.s.Devices.SetScope("studio", access.View); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	why := v.end()
	if time.Since(start) > 3*time.Second || !strings.Contains(why, "attic no longer lets studio do this: it needs act") {
		t.Errorf("ended after %s: %q", time.Since(start), why)
	}
	typed, _ := pane.seen()
	if typed != "" {
		t.Errorf("typed: %q", typed)
	}
}

// studio removes attic while it watches attic's agent: the stream ends,
// cut by studio or by attic (told it left), whichever is first.
func TestAttachRemovedMachineCuts(t *testing.T) {
	a, b, _, _, _, local := attachPair(t)
	v, code, msg := open(t, local, "k3f9a2@a", rule.View, 80, 24)
	if v == nil {
		t.Fatalf("open: %d %s", code, msg)
	}
	v.screen("a screen", func(panes.Screen) bool { return true })
	// attic is done with its own removal (it writes its files) before the
	// test's folders go.
	left := watchLeft(b)
	defer waitFor(t, "attic done leaving", 5*time.Second, func() bool { return left.said() != "" })
	start := time.Now()
	_, _ = a.s.Node.Remove(context.Background(), "attic")
	_ = v.conn.SetReadDeadline(time.Now().Add(6 * time.Second))
	for {
		f, err := attach.ReadFrame(v.br, rule.MaxScreenFrame)
		if err != nil {
			t.Errorf("no End within 6s after removal (%v)", err)
			return
		}
		if f.Kind == attach.End {
			if time.Since(start) > 3*time.Second || !strings.HasSuffix(string(f.Payload), " is no longer in the workspace") {
				t.Errorf("ended after %s: %q", time.Since(start), f.Payload)
			}
			return
		}
	}
}
