package link

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// A board that says hello, then stops reading: the deck's answer can't get
// through. The session ends after WriteTimeout instead of waiting for good,
// and a handover doesn't wait on it either.
func TestStuckBoardEndsItsSession(t *testing.T) {
	old := WriteTimeout
	WriteTimeout = 200 * time.Millisecond
	t.Cleanup(func() { WriteTimeout = old })
	srv, _ := testDeck(t)
	deckEnd, boardEnd := net.Pipe() // a write waits until the other end reads
	t.Cleanup(func() { deckEnd.Close(); boardEnd.Close() })
	s := NewSession(ServerDeck{srv}, deckEnd, "test")
	ended := make(chan error, 1)
	go func() { ended <- s.Run(context.Background()) }()

	w, _ := Encode(hi("AA:BB:CC:00:11:22"))
	if _, err := boardEnd.Write(w); err != nil {
		t.Fatal(err)
	}
	// The board reads nothing more.
	select {
	case err := <-ended:
		if !errors.Is(err, errStuck) {
			t.Fatalf("ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session waits on a board that stopped reading")
	}
	s.handOver() // too late, and harmless
	if err := s.send(hi("AA:BB:CC:00:11:22")); !errors.Is(err, errStuck) {
		t.Fatalf("a later send: %v", err)
	}
}
