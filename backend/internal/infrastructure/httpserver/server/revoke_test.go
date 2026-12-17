package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
)

// docs/protocol.md: a revoked device loses access at once, on the
// connections it has open too. Its GET /v1/events stream ends within
// RecheckEvery and carries no more of the deck's state; a kept-alive
// connection's next request is refused; a device given a lower scope loses
// a stream it opened with the higher one.

// streamUntilCut opens /v1/events as device, checks a change arrives, cuts
// the device off, keeps changing the deck, and says how long the stream ran
// on after the cut (false: still running after the bound).
func streamUntilCut(t *testing.T, device string, cut func(*devices.Registry) error) (time.Duration, bool) {
	t.Helper()
	s, _ := newTestServer()
	srv, client := tlsServer(t, s, device)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/events", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: /v1/events %d", device, resp.StatusCode)
	}
	events := make(chan string, 64)
	go func() {
		defer close(events)
		rd := bufio.NewReader(resp.Body)
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "data: ") {
				events <- line
			}
		}
	}()
	next := func() string {
		select {
		case e := <-events:
			return e
		case <-time.After(3 * time.Second):
			t.Fatal("no event")
		}
		return ""
	}
	if e := next(); !strings.Contains(e, `"title":"one"`) {
		t.Fatalf("first event: %s", e)
	}
	s.Store.Update("a1", func(e *sessions.Entry) bool { e.A.Title = "before"; return true })
	if e := next(); !strings.Contains(e, `"title":"before"`) {
		t.Fatalf("change before the cut: %s", e)
	}

	if err := cut(s.Devices); err != nil {
		t.Fatal(err)
	}
	cutAt := time.Now()
	stop := make(chan struct{})
	defer close(stop)
	go func() { // the deck goes on changing
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			s.Store.Update("a1", func(e *sessions.Entry) bool { e.A.Title = fmt.Sprint("after-", i); return true })
		}
	}()
	limit := time.After(httpserver.RecheckEvery + 1500*time.Millisecond)
	for {
		select {
		case _, open := <-events:
			if !open {
				return time.Since(cutAt), true
			}
		case <-limit:
			return 0, false
		}
	}
}

func TestRevokedDeviceStreamEnds(t *testing.T) {
	for _, c := range []struct {
		name, device string
		cut          func(*devices.Registry) error
	}{
		{"revoked", "panel", func(r *devices.Registry) error { return r.Revoke("panel") }},
		{"removed", "panel", func(r *devices.Registry) error { return r.Remove("panel") }},
		{"admin down to view", "boss", func(r *devices.Registry) error { return r.SetScope("boss", access.View) }},
		{"act down to view", "panel", func(r *devices.Registry) error { return r.SetScope("panel", access.View) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			took, ended := streamUntilCut(t, c.device, c.cut)
			if !ended {
				t.Fatalf("/v1/events still streams the deck's state after the device was %s", c.name)
			}
			t.Logf("ended %v after the cut", took)
		})
	}
}

// A kept-alive connection of a revoked device: the next request on that
// same connection is refused.
func TestRevokedDeviceKeptAliveConnectionRefused(t *testing.T) {
	s, _ := newTestServer()
	srv, client := tlsServer(t, s, "panel")
	get := func() (int, bool) {
		var reused bool
		ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
			GotConn: func(i httptrace.GotConnInfo) { reused = i.Reused }})
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/state", nil)
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		r.Body.Close()
		return r.StatusCode, reused
	}
	if code, _ := get(); code != http.StatusOK {
		t.Fatalf("paired: %d", code)
	}
	_ = s.Devices.Revoke("panel")
	code, reused := get()
	if !reused {
		t.Fatal("the second request didn't reuse the connection: the test proves nothing")
	}
	if code != http.StatusUnauthorized {
		t.Fatalf("revoked, kept-alive connection: %d, want 401", code)
	}
}
