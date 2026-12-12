package link

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// countWrites counts the writes that reach the port.
type countWrites struct {
	io.ReadWriter
	n atomic.Int32
}

func (c *countWrites) Write(b []byte) (int, error) {
	c.n.Add(1)
	return c.ReadWriter.Write(b)
}

// stuckBoard runs a session for a board that says hello, then stops
// reading: the deck's answer can't get through.
func stuckBoard(t *testing.T, ctx context.Context) (*Session, *countWrites, chan error) {
	t.Helper()
	srv, _ := testDeck(t)
	deckEnd, boardEnd := net.Pipe() // a write waits until the other end reads
	t.Cleanup(func() { deckEnd.Close(); boardEnd.Close() })
	port := &countWrites{ReadWriter: deckEnd}
	s := NewSession(ServerDeck{srv}, port, "test")
	ended := make(chan error, 1)
	go func() { ended <- s.Run(ctx) }()
	w, _ := Encode(hi("AA:BB:CC:00:11:22"))
	if _, err := boardEnd.Write(w); err != nil {
		t.Fatal(err)
	}
	return s, port, ended
}

// The session ends after WriteTimeout instead of waiting for good, and
// nothing more is written to the port after the write that gave up.
func TestStuckBoardEndsItsSession(t *testing.T) {
	old := WriteTimeout
	WriteTimeout = 200 * time.Millisecond
	t.Cleanup(func() { WriteTimeout = old })
	s, port, ended := stuckBoard(t, context.Background())
	select {
	case err := <-ended:
		if !errors.Is(err, errStuck) {
			t.Fatalf("ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session waits on a board that stopped reading")
	}
	before := port.n.Load()
	s.handOver() // too late, and harmless
	for i := 0; i < 3; i++ {
		if err := s.send(hi("AA:BB:CC:00:11:22")); !errors.Is(err, errStuck) {
			t.Fatalf("a later send: %v", err)
		}
	}
	if n := port.n.Load(); n != before {
		t.Errorf("%d more writes after the one that gave up", n-before)
	}
	if !s.writePending() {
		t.Error("the write that gave up is not counted as pending")
	}
}

// A stop or a handover doesn't wait for the rest of WriteTimeout.
func TestStuckWriteEndsOnAStop(t *testing.T) {
	old := WriteTimeout
	WriteTimeout = time.Minute
	t.Cleanup(func() { WriteTimeout = old })
	for _, how := range []string{"stop", "handover"} {
		ctx, cancel := context.WithCancel(context.Background())
		s, _, ended := stuckBoard(t, ctx)
		time.Sleep(100 * time.Millisecond) // the Welcome is stuck by now
		t0 := time.Now()
		if how == "stop" {
			cancel()
		} else {
			s.handOver()
		}
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the session waits out the stuck write", how)
		}
		if d := time.Since(t0); d > 2*time.Second {
			t.Errorf("%s: took %v", how, d)
		}
		cancel()
	}
}

// The deadline the docs promise.
func TestWriteTimeoutIsTenSeconds(t *testing.T) {
	if WriteTimeout != 10*time.Second {
		t.Fatalf("WriteTimeout is %v; docs/link/protocol.md says 10 s", WriteTimeout)
	}
}
