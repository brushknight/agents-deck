package daemon

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/codex"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
)

// errExternal answers actions that only the owning app can perform.
var errExternal = errors.New("this is a Codex app session — answer, interrupt or stop it in the Codex app")

// externalErr is the reason an external agent can't take an action.
func externalErr(e sessions.Entry) error {
	if e.A.Tool == "claude" {
		return errLive
	}
	return errExternal
}

// codexWatch mirrors recent Codex app/CLI threads onto the board.
type codexWatch struct {
	mu     sync.Mutex
	hidden map[string]int64 // thread id -> updated_at_ms when hidden
}

func (d *Daemon) codexWindow() time.Duration {
	if d.Cfg.CodexWindowHours > 0 {
		return time.Duration(d.Cfg.CodexWindowHours * float64(time.Hour))
	}
	return 6 * time.Hour
}

// WatchCodex polls Codex's state every few seconds. Until Codex has made its
// data folder (it isn't installed, or hasn't run yet) it only looks for the
// folder, once a minute.
func (d *Daemon) WatchCodex(ctx context.Context) {
	if d.Isolated { // a test deck: never other apps' sessions
		return
	}
	if d.Cfg.Codex != nil && !*d.Cfg.Codex {
		return
	}
	for {
		if _, err := os.Stat(codex.Home()); err == nil {
			break
		}
		if !wait(ctx, time.Minute) {
			return
		}
	}
	var r codexReads
	for {
		threads, err := codex.RecentThreads(d.codexWindow())
		if ts, ok := r.list(threads, err, func() ([]codex.Thread, error) {
			return codex.RolloutThreads(d.codexWindow())
		}); ok {
			d.syncCodex(ts)
		}
		if !wait(ctx, 2*time.Second) {
			return
		}
	}
}

// codexReads turns each read of Codex's thread list into the list to show.
// A failed read says nothing about the threads, so it never empties the
// board: the last good list stays, or, before any read worked, the threads
// from the rollout logs; with neither, the board stays as it is (ok false).
// It logs an error when it differs from the last one,
// and once when reads work again.
type codexReads struct {
	good     []codex.Thread
	haveGood bool
	lastErr  string
}

func (r *codexReads) list(threads []codex.Thread, err error, rollouts func() ([]codex.Thread, error)) (ts []codex.Thread, ok bool) {
	if err == nil {
		if r.lastErr != "" {
			log.Printf("codex: reading Codex's threads again")
			r.lastErr = ""
		}
		r.good, r.haveGood = threads, true
		return threads, true
	}
	if msg := err.Error(); msg != r.lastErr {
		log.Printf("codex: %v (keeping the threads already shown)", err)
		r.lastErr = msg
	}
	if r.haveGood {
		return r.good, true
	}
	ts, err = rollouts()
	return ts, err == nil
}

func (d *Daemon) syncCodex(threads []codex.Thread) {
	d.codex.mu.Lock()
	hidden := d.codex.hidden
	d.codex.mu.Unlock()
	want := map[string]codex.Thread{}
	for _, t := range threads {
		if t.RolloutPath == "" || hidden[t.ID] >= t.UpdatedAtMs && hidden[t.ID] != 0 {
			continue
		}
		want[codex.AgentID(t.ID)] = t
	}
	// Drop threads that aged out, were archived or hidden.
	for _, e := range d.Store.Entries() {
		if e.External && e.A.Tool == "codex" && !inApp(e) { // Orca's and herdr's agents are theirs
			if _, ok := want[e.A.ID]; !ok {
				d.Store.Remove(e.A.ID)
			}
		}
	}
	for id, t := range want {
		if _, ok := d.Store.Get(id); !ok {
			e := &sessions.Entry{External: true, SessionID: t.ID, Transcript: t.RolloutPath}
			e.A = model.Agent{ID: id, Tool: "codex", External: true, Status: model.Idle,
				Title: t.DisplayTitle(), Cwd: t.Cwd, Folder: filepath.Base(t.Cwd), Branch: t.Branch, Model: t.Model}
			var since time.Time
			if t.UpdatedAtMs > 0 { // idle since Codex last wrote to it, not since the deck (re)started
				since = time.UnixMilli(t.UpdatedAtMs)
			}
			d.Store.AddSince(e, since)
		}
		// Read the rollout log before the store's lock; fold it in under it.
		cur, _ := d.Store.Get(id)
		tail := d.codexSource().Read(cur.Transcript, cur.TranscriptTail)
		// The app was closed mid-turn: nothing written for a while means it isn't working.
		quiet := false
		var wrote time.Time
		if st, err := os.Stat(cur.Transcript); err == nil && time.Since(st.ModTime()) > 10*time.Minute {
			quiet, wrote = true, st.ModTime()
		}
		d.Store.Update(id, func(e *sessions.Entry) bool {
			changed := applyReport(e, tail)
			if t.UpdatedAtMs > 0 && e.MarkActiveStep(time.UnixMilli(t.UpdatedAtMs)) { // Codex's own time
				changed = true
			}
			if title := t.DisplayTitle(); title != e.A.Title {
				e.A.Title, changed = title, true
			}
			if t.Branch != "" && t.Branch != e.A.Branch {
				e.A.Branch, changed = t.Branch, true
			}
			if quiet && (e.A.Status == model.Running || e.A.Status == model.Waiting) {
				e.ApplyAt(agent.Done, wrote) // idle since its log went quiet
				changed = true
			}
			return changed
		})
	}
}

// codexSource reads Codex's rollout logs (the sessions port).
func (d *Daemon) codexSource() sessions.Source {
	if d.rollouts != nil {
		return d.rollouts
	}
	return codex.Source{}
}

// focusExternal opens the thread in the Codex app (codex:// deep link; no Apple events).
// It needs the Codex app installed: with only the CLI there is nothing to open.
func (d *Daemon) focusExternal(e sessions.Entry) error {
	d.Store.Update(e.A.ID, func(x *sessions.Entry) bool { was := x.A.Unseen; x.A.Unseen = false; return was })
	if err := proc.Open("codex://threads/" + e.SessionID); err != nil {
		return err
	}
	log.Printf("focus %s: opened codex thread", e.A.ID)
	return nil
}

// hideExternal keeps a Codex thread off the board until it has new activity.
func (d *Daemon) hideExternal(e sessions.Entry) {
	d.codex.mu.Lock()
	if d.codex.hidden == nil {
		d.codex.hidden = map[string]int64{}
	}
	d.codex.hidden[e.SessionID] = time.Now().UnixMilli()
	d.codex.mu.Unlock()
	d.Store.Remove(e.A.ID)
}
