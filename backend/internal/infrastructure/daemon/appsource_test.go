package daemon

import (
	"fmt"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cmux"
)

// readLog is a sessions.Source that records where each read starts and
// reports nothing.
type readLog struct {
	mu    sync.Mutex
	reads []string // "path@offset"
}

func (s *readLog) Read(transcript string, tail sessions.TranscriptTail) sessions.Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, fmt.Sprintf("%s@%d", transcript, tail.Offset))
	return nil
}

// oldSession is a Claude agent in an app, 900 bytes into its old session's
// transcript.
func oldSession(id, app string, s sessions.Session) *sessions.Entry {
	e := &sessions.Entry{External: true, SessionID: "s-old", Transcript: "/work/old.jsonl", Session: s}
	e.Offset, e.Pending = 900, `{"type":"assi`
	e.A = model.Agent{ID: id, Tool: "claude", App: app, External: true, Status: model.Idle}
	return e
}

// An app agent whose Claude session changed is read from the start of the
// new session's transcript, and then starts over there.
func TestAppWatchersReadANewSessionFromItsStart(t *testing.T) {
	t.Run("herdr", func(t *testing.T) {
		src := &readLog{}
		d := &Daemon{Store: store.New(nil, "test", "0"), transcripts: src}
		id := herdrAgentID(sock, "term_1")
		d.Store.Add(oldSession(id, "herdr", sessions.Herdr(sock, "w1:p2")))
		d.live.reported = []claude.Live{{SessionID: "s-new", Transcript: "/work/new.jsonl"}}
		snap := herdrSnap("idle", 1)
		a := &snap[sock].Agents[0]
		a.Agent = "claude"
		a.Session = &struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}{"id", "s-new"}
		d.syncHerdr(snap)
		e, _ := d.Store.Get(id)
		if len(src.reads) != 1 || src.reads[0] != "/work/new.jsonl@0" {
			t.Fatalf("reads %v", src.reads)
		}
		if e.SessionID != "s-new" || e.Transcript != "/work/new.jsonl" || e.Offset != 0 || e.Pending != "" {
			t.Fatalf("session %q %q offset %d pending %q", e.SessionID, e.Transcript, e.Offset, e.Pending)
		}
	})
	t.Run("orca", func(t *testing.T) {
		src := &readLog{}
		d := &Daemon{Store: store.New(nil, "test", "0"), transcripts: src}
		d.orca.client = &fakeOrca{}
		id := orcaAgentID("tab1:leaf1")
		d.Store.Add(oldSession(id, "orca", sessions.Orca("term_1", "tab1:leaf1")))
		d.live.reported = []claude.Live{{SessionID: "s-new", Transcript: "/work/new.jsonl", Cwd: "/work/app"}}
		d.syncOrca(orcaSnap("working", "", "", 1))
		e, _ := d.Store.Get(id)
		if len(src.reads) != 1 || src.reads[0] != "/work/new.jsonl@0" {
			t.Fatalf("reads %v", src.reads)
		}
		if e.SessionID != "s-new" || e.Transcript != "/work/new.jsonl" || e.Offset != 0 || e.Pending != "" {
			t.Fatalf("session %q %q offset %d pending %q", e.SessionID, e.Transcript, e.Offset, e.Pending)
		}
	})
	t.Run("cmux", func(t *testing.T) {
		src := &readLog{}
		d := &Daemon{Store: store.New(nil, "test", "0"), transcripts: src}
		id := cmuxAgentID("S1")
		d.Store.Add(oldSession(id, "cmux", sessions.Cmux("S1")))
		d.syncCmux([]cmux.Session{{ID: "s-new", Surface: "S1", PID: 101, Cwd: "/work/api", Transcript: "/work/new.jsonl", Lifecycle: "running", Updated: 1}})
		e, _ := d.Store.Get(id)
		if len(src.reads) != 1 || src.reads[0] != "/work/new.jsonl@0" {
			t.Fatalf("reads %v", src.reads)
		}
		if e.SessionID != "s-new" || e.Offset != 0 || e.Pending != "" {
			t.Fatalf("session %q offset %d pending %q", e.SessionID, e.Offset, e.Pending)
		}
	})
}
