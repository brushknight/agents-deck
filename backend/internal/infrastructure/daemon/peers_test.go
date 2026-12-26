package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

// The marker is in each message's body; it must reach neither an event nor
// a day file.
const peerMarker = "MARKER-2c9e-message-body"

// peerLine is a hand-written transcript line for a message from another
// session, in Claude Code 2.1's shape (made-up names and socket folder).
func peerLine(at time.Time, pid, msgID, name string) string {
	return `{"type":"user","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","isMeta":true,"origin":{"kind":"peer","from":"uds:/tmp/sockets/` + pid +
		`.sock","msg_id":"` + msgID + `","name":"` + name + `","body":"` + peerMarker + `"},"message":{"role":"user","content":"` + peerMarker + `"}}`
}

// seen keeps every event the log sends, in order.
type seen struct {
	mu sync.Mutex
	ev []traffic.Event
}

func (s *seen) all() []traffic.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]traffic.Event(nil), s.ev...)
}

func watchLog(t *testing.T, log *traffic.Log) *seen {
	s := &seen{}
	log.OnAdd(func(e traffic.Event) {
		s.mu.Lock()
		s.ev = append(s.ev, e)
		s.mu.Unlock()
	})
	t.Cleanup(func() { log.OnAdd(nil) })
	return s
}

func peerDaemon(t *testing.T) (*Daemon, *traffic.Log, *seen) {
	st := store.New(nil, "test", "0")
	st.Add(&sessions.Entry{SessionID: "5e55a000-0000-4000-8000-000000000001", A: model.Agent{ID: "lead01", Title: "Garden Lead", Tool: "claude"}})
	st.Add(&sessions.Entry{SessionID: "5e55a000-0000-4000-8000-000000000002", A: model.Agent{ID: "eng001", Title: "Seed Sorter", Tool: "claude"}})
	st.Add(&sessions.Entry{A: model.Agent{ID: "twin01", Title: "Twin", Tool: "claude"}})
	st.Add(&sessions.Entry{A: model.Agent{ID: "twin02", Title: "Twin", Tool: "claude"}})
	d := &Daemon{Store: st}
	d.startPeers()
	t.Cleanup(func() { claude.PeerMessage = nil })
	log := traffic.New(time.Now)
	got := watchLog(t, log)
	d.CountMessages(log, nil)
	d.setPeerSessions([]claude.Live{{PID: 4242, SessionID: "5e55a000-0000-4000-8000-000000000001"}})
	return d, log, got
}

// waitEvents waits for n events (counting runs on its own goroutine).
func waitEvents(t *testing.T, s *seen, n int) []traffic.Event {
	t.Helper()
	for range 200 {
		if r := s.all(); len(r) >= n {
			time.Sleep(20 * time.Millisecond) // and no more than n
			return s.all()
		}
		time.Sleep(5 * time.Millisecond)
	}
	return s.all()
}

func TestPeerMessages(t *testing.T) {
	d, log, got := peerDaemon(t)
	now := time.Now()
	lines := []string{
		peerLine(now.Add(-time.Hour), "4242", "00000000-0000-4000-8000-0000000000a0", "Garden Lead"),   // before the service started: counted then, or never
		peerLine(now.Add(time.Second), "4242", "00000000-0000-4000-8000-0000000000a1", "Renamed"),      // by process id
		peerLine(now.Add(2*time.Second), "777", "00000000-0000-4000-8000-0000000000a2", "Seed Sorter"), // by exact title
		peerLine(now.Add(3*time.Second), "778", "00000000-0000-4000-8000-0000000000a3", "seed sorter"), // not exact: unknown
		peerLine(now.Add(4*time.Second), "779", "00000000-0000-4000-8000-0000000000a4", "Twin"),        // two agents named so: unknown
		peerLine(now.Add(5*time.Second), "4242", "00000000-0000-4000-8000-0000000000a1", "Renamed"),    // the same message again
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	_ = os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	d.Store.Update("eng001", func(e *sessions.Entry) bool { e.Transcript = path; return false })
	d.Store.Each(func(e *sessions.Entry) bool {
		if e.Transcript != "" {
			claude.Tail(e.Transcript, e.TranscriptTail).Apply(e)
		}
		return false
	})
	// Re-reading the whole transcript (a restart, a replaced file) counts nothing again.
	d.Store.Update("eng001", func(e *sessions.Entry) bool {
		e.Offset, e.Pending = 0, ""
		claude.Tail(e.Transcript, e.TranscriptTail).Apply(e)
		return false
	})

	senders := []string{}
	for _, e := range waitEvents(t, got, 4) {
		if e.To != "eng001" {
			t.Errorf("event: %+v", e)
		}
		senders = append(senders, e.From)
	}
	if want := "lead01 eng001 unknown unknown"; strings.Join(senders, " ") != want {
		t.Errorf("senders: %v, want %s", senders, want)
	}
	// What the log keeps has no text: no message body, no sender's name.
	if b, _ := json.Marshal(log.Pairs()); strings.Contains(string(b), peerMarker) || strings.Contains(string(b), "Garden Lead") {
		t.Errorf("kept text:\n%s", b)
	}
}

func TestPeerMessagesOff(t *testing.T) {
	d, log, got := peerDaemon(t)
	var on atomic.Bool
	d.CountMessages(log, on.Load)
	d.peerMessage(&sessions.Entry{A: model.Agent{ID: "eng001"}}, claude.Peer{ID: "00000000-0000-4000-8000-0000000000b1", PID: 4242, At: time.Now().Add(time.Second)})
	if r := waitEvents(t, got, 1); len(r) != 0 {
		t.Errorf("off, yet counted: %+v", r)
	}
	on.Store(true)
	d.peerMessage(&sessions.Entry{A: model.Agent{ID: "eng001"}}, claude.Peer{ID: "00000000-0000-4000-8000-0000000000b2", PID: 4242, At: time.Now().Add(time.Second)})
	if r := waitEvents(t, got, 1); len(r) != 1 || r[0].From != "lead01" {
		t.Errorf("on: %+v", r)
	}
}
