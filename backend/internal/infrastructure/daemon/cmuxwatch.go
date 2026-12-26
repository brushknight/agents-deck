package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cmux"
)

// cmuxWatch mirrors the Claude agents running in cmux's terminals onto the
// board: their state from cmux's Claude hooks, numbers from their
// transcripts, and focus / answer / interrupt through cmux's socket.
type cmuxWatch struct {
	mu       sync.Mutex
	sessions func() ([]cmux.Session, error) // cmux.Sessions; a fake in tests
	dial     func() cmuxAPI                 // cmux.Client; a fake in tests
	hidden   map[string]float64             // agent id -> its session's updatedAt when you hid it
	denied   bool                           // the socket refused us (logged once)
}

// cmuxAPI is what the deck asks of cmux's socket.
type cmuxAPI interface {
	Screen(surface string) (string, error)
	SendText(surface, text string) error
	SendKey(surface, key string) error
	Focus(surface string) error
}

func cmuxAgentID(surface string) string {
	sum := sha256.Sum256([]byte("cmux:" + surface))
	return "m" + hex.EncodeToString(sum[:])[:5]
}

// WatchCmux reads cmux's Claude sessions every 2 seconds (no-op with
// "cmux": false in config.json).
func (d *Daemon) WatchCmux(ctx context.Context) {
	if d.Isolated { // a test deck: never other apps' sessions
		return
	}
	if d.Cfg.Cmux != nil && !*d.Cfg.Cmux {
		return
	}
	logged := ""
	for {
		list, err := d.cmuxSessions()
		if err != nil {
			if err.Error() != logged {
				log.Printf("cmux: %v", err)
			}
			logged = err.Error()
		} else {
			logged = ""
			d.syncCmux(list)
		}
		if !wait(ctx, 2*time.Second) {
			return
		}
	}
}

func (d *Daemon) cmuxSessions() ([]cmux.Session, error) {
	d.cmux.mu.Lock()
	f := d.cmux.sessions
	d.cmux.mu.Unlock()
	if f != nil {
		return f()
	}
	return cmux.Sessions()
}

func (d *Daemon) cmuxClient() cmuxAPI {
	d.cmux.mu.Lock()
	defer d.cmux.mu.Unlock()
	if d.cmux.dial != nil {
		return d.cmux.dial()
	}
	return cmux.Client{Socket: cmux.Socket()}
}

// cmuxDenied logs the first refusal with what to change in cmux.
func (d *Daemon) cmuxDenied(err error) {
	d.cmux.mu.Lock()
	first := !d.cmux.denied
	d.cmux.denied = true
	d.cmux.mu.Unlock()
	if first {
		log.Printf("cmux: %v", err)
	}
}

// syncCmux puts cmux's running Claude sessions on the board, and takes off
// the ones that are gone.
func (d *Daemon) syncCmux(list []cmux.Session) {
	d.cmux.mu.Lock()
	hidden := d.cmux.hidden
	d.cmux.mu.Unlock()
	want := map[string]cmux.Session{}
	for _, s := range list {
		id := cmuxAgentID(s.Surface)
		if h, ok := hidden[id]; ok && h >= s.Updated {
			continue
		}
		want[id] = s
	}
	for _, e := range d.Store.Entries() {
		if e.A.App == "cmux" {
			if _, ok := want[e.A.ID]; !ok {
				d.Store.Remove(e.A.ID)
			}
		}
	}
	for id, s := range want {
		if _, ok := d.Store.Get(id); !ok {
			e := &sessions.Entry{External: true, Session: sessions.Cmux(s.Surface)}
			e.A = model.Agent{ID: id, Tool: "claude", External: true, App: "cmux", Status: model.Idle,
				Title: filepath.Base(s.Cwd), Cwd: s.Cwd, Folder: filepath.Base(s.Cwd)}
			d.Store.AddSince(e, cmux.Since(s)) // since cmux's hooks last spoke, not since the deck (re)started
		}
		cur, _ := d.Store.Get(id)
		// A new question: its options are on the agent's screen. Read it
		// outside the store's lock.
		var screen string
		if s.Lifecycle == "needsInput" && cur.CmuxTurn != s.Updated {
			var err error
			if screen, err = d.cmuxClient().Screen(s.Surface); errors.Is(err, cmux.ErrDenied) {
				d.cmuxDenied(err)
			}
		}
		// The transcript too, as it will be once the session is set below.
		path, tail := cur.Transcript, cur.TranscriptTail
		if cur.SessionID != s.ID {
			path, tail = s.Transcript, sessions.TranscriptTail{}
		}
		r := cmux.Report{Session: s, Screen: screen, Tail: d.source().Read(path, tail)}
		if path != "" {
			r.Turn, r.Tool = claude.TranscriptTurn(path, 10*time.Minute)
			r.Interrupted = claude.InterruptedAt(path)
		}
		// cmux lists only sessions whose process is alive; when it started
		// is not known here.
		r.Subagents = claude.Subagents(path, time.Time{}, time.Now())
		d.Store.Update(id, r.Apply)
	}
}

// ---- actions --------------------------------------------------------------

// cmuxHide keeps a cmux agent off the board until its state changes.
func (d *Daemon) cmuxHide(e sessions.Entry) {
	at := float64(1 << 62)
	if list, err := d.cmuxSessions(); err == nil {
		for _, s := range list {
			if s.Surface == e.CmuxSurface {
				at = s.Updated
			}
		}
	}
	d.cmux.mu.Lock()
	if d.cmux.hidden == nil {
		d.cmux.hidden = map[string]float64{}
	}
	d.cmux.hidden[e.A.ID] = at
	d.cmux.mu.Unlock()
	d.Store.Remove(e.A.ID)
}
