package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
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

// linked makes studio see attic as reachable at srv (a TLS test server
// standing in for attic's listener), over srv's own client.
func linked(t *testing.T, m *Manager, srv *httptest.Server) {
	t.Helper()
	if err := m.put(Machine{Name: "attic", Address: srv.Listener.Addr().String(), Cert: "x"}); err != nil { // joined: it has a certificate
		t.Fatal(err)
	}
	m.lmu.Lock()
	p := m.peer("attic")
	p.reachable, p.awaySince, p.client, p.clientCert = true, time.Time{}, srv.Client(), "x"
	m.lmu.Unlock()
}

func queuedPrompt(text string) machines.Call {
	return machines.Call{Method: "POST", Path: "/v1/agents/k3f9a2/prompt", Body: []byte(`{"text":"` + text + `","mode":"queue"}`)}
}

// The machine is back (its heartbeat answered) before its outbox went out.
// A prompt queued then goes behind the waiting ones, never live past them:
// three wait, attic comes back, a fourth is queued while the three are
// being sent, and attic gets all four in order.
func TestQueuedCallsKeepTheirOrderWhenTheMachineIsBack(t *testing.T) {
	m, _ := sender(t)
	for _, text := range []string{"q1", "q2", "q3"} {
		if _, waiting, _, err := m.Forward(context.Background(), "attic", queuedPrompt(text), true); err != nil || waiting == nil {
			t.Fatalf("%s while away: %v %+v", text, err, waiting)
		}
	}
	var mu sync.Mutex
	var got []string
	fourth, sent := make(chan error, 1), false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Calls []machines.Call }
		var one machines.Call
		if r.URL.Path == "/node/v1/act" {
			_ = json.NewDecoder(r.Body).Decode(&one)
			in.Calls = []machines.Call{one}
		} else {
			_ = json.NewDecoder(r.Body).Decode(&in)
		}
		mu.Lock()
		first := !sent
		sent = true
		for _, c := range in.Calls {
			var b struct{ Text string }
			_ = json.Unmarshal(c.Body, &b)
			got = append(got, strings.TrimPrefix(r.URL.Path, "/node/v1/")+":"+b.Text)
		}
		mu.Unlock()
		if first { // the outbox is being sent: a fourth prompt comes in now
			_, _, _, err := m.Forward(context.Background(), "attic", queuedPrompt("q4"), true)
			fourth <- err
		}
		var out []machines.Answer
		for _, c := range in.Calls {
			out = append(out, machines.Answer{Key: c.Key, Code: http.StatusAccepted})
		}
		if r.URL.Path == "/node/v1/act" {
			writeJSON(w, http.StatusOK, out[0])
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"answers": out})
	}))
	defer srv.Close()
	linked(t, m, srv)
	m.deliver(context.Background(), "attic")
	if err := <-fourth; err != nil {
		t.Fatal(err)
	}
	want := "outbox:q1 outbox:q2 outbox:q3 outbox:q4"
	if s := strings.Join(got, " "); s != want {
		t.Fatalf("attic got %s, want %s", s, want)
	}
	// With nothing waiting, a queued prompt goes live again.
	got = nil
	if a, waiting, _, err := m.Forward(context.Background(), "attic", queuedPrompt("q5"), true); err != nil || waiting != nil || a.Code != http.StatusAccepted || strings.Join(got, " ") != "act:q5" {
		t.Fatalf("q5: %v %+v %+v %v", err, waiting, a, got)
	}
}

// A live call that doesn't run: what the caller hears depends on what
// happened. It never left: out of reach. It left and no answer came: it
// may have run. attic said 503: it did not run. attic said 403 (this
// machine is out of its workspace): that answer, as it is. A call that may
// wait is kept in each case where it didn't run, and gets a 403 as it is.
func TestLiveCallFailures(t *testing.T) {
	old := ActTimeout
	ActTimeout = 300 * time.Millisecond
	defer func() { ActTimeout = old }()
	answer := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		}
	}
	for _, c := range []struct {
		name    string
		handler http.HandlerFunc
		closed  bool // attic's listener is gone: no connection
		why     machinerule.Why
		code    int // attic's answer goes back as it is
	}{
		{name: "no connection", closed: true, why: machinerule.Away},
		{name: "no answer in time", handler: func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(ActTimeout + 200*time.Millisecond) // past the caller's wait
		}, why: machinerule.NoAnswer},
		{name: "can't keep keys", handler: answer(http.StatusServiceUnavailable, `{"error":"this machine can't keep which calls ran now: try again later"}`), why: machinerule.NotKept},
		{name: "removed there", handler: answer(http.StatusForbidden, `{"error":"attic no longer has studio in its workspace, or not with this certificate"}`), code: http.StatusForbidden},
		{name: "ran", handler: answer(http.StatusOK, `{"key":"k","code":204}`), code: http.StatusNoContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := sender(t)
			srv := httptest.NewTLSServer(c.handler)
			defer srv.Close()
			linked(t, m, srv)
			if c.closed {
				srv.Close()
			}
			interrupt := machines.Call{Method: "POST", Path: "/v1/agents/k3f9a2/interrupt"}
			a, waiting, _, err := m.Forward(context.Background(), "attic", interrupt, false)
			var away *machines.OutOfReach
			switch {
			case c.code != 0:
				if err != nil || a.Code != c.code {
					t.Fatalf("may not wait: %v %+v", err, a)
				}
				if c.code == http.StatusForbidden && !strings.Contains(string(a.Body), "no longer has studio") {
					t.Fatalf("403 body: %s", a.Body)
				}
			case !errors.As(err, &away) || away.Why != c.why || waiting != nil:
				t.Fatalf("may not wait: %v (%+v) %+v", err, away, waiting)
			}
			a, waiting, _, err = m.Forward(context.Background(), "attic", queuedPrompt("later"), true)
			kept := waiting != nil
			if err != nil || kept != (c.code == 0) || (!kept && a.Code != c.code) {
				t.Fatalf("may wait: kept %v, %v %+v", kept, err, a)
			}
		})
	}
}

// Since when a machine is out of reach outlives a restart of this deck: a
// new Manager on the same folder that never reached attic shows the time
// it went away, not the restart.
func TestAwaySinceOutlivesARestart(t *testing.T) {
	m, now := sender(t)
	went := *now
	m.lmu.Lock()
	m.peer("attic").lastOK = went.Add(-time.Second)
	m.lmu.Unlock()
	*now = went.Add(time.Minute) // past AwayAfter
	m.watch()
	if s := m.awaySince("attic"); !s.Equal(went.Add(-time.Second)) {
		t.Fatalf("away since %v", s)
	}
	restarted := &Manager{Name: "studio", Path: m.Path}
	restarted.Dir = m.Dir
	restarted.SetClock(func() time.Time { return went.Add(time.Hour) })
	restarted.lmu.Lock()
	restarted.peer("attic") // as Run's dial loop makes it
	restarted.lmu.Unlock()
	restarted.watch()
	if s := restarted.awaySince("attic"); !s.Equal(went.Add(-time.Second)) {
		t.Fatalf("after a restart: away since %v, want %v", s, went.Add(-time.Second))
	}
	// Back: the kept time goes.
	restarted.lmu.Lock()
	restarted.peer("attic").lastOK = went.Add(time.Hour)
	restarted.lmu.Unlock()
	restarted.watch()
	if _, err := os.Stat(restarted.awaySincePath("attic")); !os.IsNotExist(err) {
		t.Fatalf("kept after attic came back: %v", err)
	}
}
