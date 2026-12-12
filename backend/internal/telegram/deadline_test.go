package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A Bot API call that hangs ends after callWait, plus a long poll's own wait.
func TestCallsHaveADeadline(t *testing.T) {
	old := callWait
	callWait = 100 * time.Millisecond
	t.Cleanup(func() { callWait = old })
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); srv.Close() })
	a := &API{Base: srv.URL, Token: "123:made-up"}

	t0 := time.Now()
	if _, err := a.SendMessage(context.Background(), 1, "hello"); err == nil {
		t.Fatal("a hung call answered")
	}
	if d := time.Since(t0); d > 2*time.Second {
		t.Fatalf("sendMessage gave up after %v", d)
	}
	t0 = time.Now()
	if _, err := a.GetUpdates(context.Background(), 0, time.Second); err == nil {
		t.Fatal("a hung poll answered")
	}
	if d := time.Since(t0); d < time.Second || d > 3*time.Second {
		t.Fatalf("a 1 s poll gave up after %v", d)
	}
}
