package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
)

// autoRestoreGap keeps a crashing tmux server from being restarted in a loop.
const autoRestoreGap = 5 * time.Minute

// RestoreResult is what happened to one lost agent.
type RestoreResult struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Action string `json:"action"` // resumed | relaunched | removed | failed
	Error  string `json:"error,omitempty"`
}

// MarkLost flags agents that ended because the tmux server went away, not by
// themselves: they stay on the board (no expiry) until restored or removed.
// Several agents gone in one tick with no server left is a crash; on daemon
// start, agents that were alive before and have no session now went down
// with the machine or the server.
func (d *Lifecycle) MarkLost(ids []string, why string) {
	d.MarkLostAsOf(ids, time.Time{}, why)
}

// MarkLostAsOf is MarkLost for what a tmux listing taken at listed showed:
// an agent started or restarted after that (a restart or a restore that ran
// meanwhile) is left alone, since the listing says nothing about its new
// session. A zero listed leaves nobody out.
func (d *Lifecycle) MarkLostAsOf(ids []string, listed time.Time, why string) {
	n := 0
	for _, id := range ids {
		d.Store.Update(id, func(e *sessions.Entry) bool {
			if e.Sim || e.External || (!listed.IsZero() && e.A.StartedAt.After(listed)) {
				return false
			}
			e.A.Lost = true
			n++
			return true
		})
	}
	if n == 0 {
		return
	}
	log.Printf("%d agent(s) lost with the tmux server (%s)", n, why)
	if d.AutoRestore != nil && d.AutoRestore() {
		select { // AutoRestores runs it, on serve's root context
		case d.restoreSignal() <- struct{}{}:
		default: // one is due already
		}
	}
}

// AutoRestoreSettle is how long an auto-restore waits before it starts.
const AutoRestoreSettle = time.Second

func (d *Lifecycle) restoreSignal() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.restoreReq == nil {
		d.restoreReq = make(chan struct{}, 1)
	}
	return d.restoreReq
}

// AutoRestores brings back the agents lost with the tmux server each time
// that happens (restore "auto"), until ctx ends. Serve runs it, so a stop
// waits for a restore under way.
func (d *Lifecycle) AutoRestores(ctx context.Context) {
	due := d.restoreSignal()
	for {
		select {
		case <-ctx.Done():
			return
		case <-due:
			d.autoRestore(ctx)
		}
	}
}

func (d *Lifecycle) autoRestore(ctx context.Context) {
	d.mu.Lock()
	if d.Now().Sub(d.lastAutoRestore) < autoRestoreGap {
		d.mu.Unlock()
		log.Printf("auto-restore skipped: the last one was less than %s ago", autoRestoreGap)
		return
	}
	d.lastAutoRestore = d.Now()
	d.mu.Unlock()
	if !wait(ctx, AutoRestoreSettle) { // let the store settle (and a starting tmux server)
		return
	}
	var later []string
	for _, r := range d.Restore() {
		log.Printf("auto-restore %s (%s): %s %s", r.ID, r.Title, r.Action, r.Error)
		if r.Error == ErrLanding.Error() {
			later = append(later, r.ID)
		}
	}
	// A handover was landing in their repository: tried again shortly,
	// not given up on.
	for try := 0; len(later) > 0 && try < landingTries; try++ {
		if !wait(ctx, LandingRetry) {
			return
		}
		var still []string
		for _, r := range d.Restore(later...) {
			log.Printf("auto-restore %s (%s), again: %s %s", r.ID, r.Title, r.Action, r.Error)
			if r.Error == ErrLanding.Error() {
				still = append(still, r.ID)
			}
		}
		later = still
	}
}

// LandingRetry is how long auto-restore waits before it tries again an
// agent a landing handover held back; it tries landingTries times.
// Tunable: tests shorten it.
var LandingRetry = 30 * time.Second

const landingTries = 20

// Restore brings back every agent lost with the tmux server: Claude agents on
// their own conversation, other tools fresh in their folder, simulated agents
// dropped. Each keeps its id, title and board position.
func (d *Lifecycle) Restore(ids ...string) []RestoreResult {
	var lost []sessions.Entry
	var out []RestoreResult
	if len(ids) == 0 {
		for _, e := range d.Store.Entries() {
			if e.A.Lost {
				lost = append(lost, e)
			}
		}
	} else {
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			e, ok := d.Store.Get(id)
			switch {
			case !ok:
				out = append(out, RestoreResult{ID: id, Action: "failed", Error: "no such agent"})
			case !e.A.Lost:
				out = append(out, RestoreResult{ID: id, Title: e.A.Title, Action: "failed", Error: "not lost with the tmux server"})
			default:
				lost = append(lost, e)
			}
		}
	}
	for i, e := range lost {
		if i > 0 {
			time.Sleep(300 * time.Millisecond) // don't start a dozen agents in the same instant
		}
		r := RestoreResult{ID: e.A.ID, Title: e.A.Title}
		var err error
		switch {
		case e.Sim:
			d.Store.Remove(e.A.ID)
			r.Action = "removed"
		case e.A.Tool == "claude" && e.SessionID != "":
			err = d.Resume(e.A.ID)
			r.Action = "resumed"
		default:
			err = d.relaunch(e)
			r.Action = "relaunched"
		}
		if err != nil {
			r.Action, r.Error = "failed", err.Error()
		} else if r.Action != "removed" {
			d.Store.Update(e.A.ID, func(x *sessions.Entry) bool { x.A.Lost = false; return true })
		}
		out = append(out, r)
	}
	return out
}

// relaunch starts a lost non-Claude agent again, fresh, in its folder.
func (d *Lifecycle) relaunch(e sessions.Entry) error {
	if _, err := os.Stat(e.A.Cwd); err != nil {
		return errors.New("folder no longer exists: " + e.A.Cwd)
	}
	if err := d.landing(e.A.Cwd); err != nil {
		return err
	}
	var inner []string
	ev := agent.Working
	switch e.A.Tool {
	case "codex", "gemini", "opencode":
		inner = []string{e.A.Tool}
	case "shell":
		inner, ev = []string{d.Commands.Shell()}, agent.Done // a shell waits at its prompt
	default:
		return fmt.Errorf("can't relaunch %q", e.A.Tool)
	}
	if err := d.Server.Start(e.TmuxName, e.A.Cwd, d.Commands.Env(e.A.ID), d.Commands.Login(inner)); err != nil {
		return err
	}
	d.Store.Update(e.A.ID, func(x *sessions.Entry) bool {
		x.Apply(ev)
		x.A.StartedAt = d.Now().UTC()
		return true
	})
	return nil
}

// RestoreJSON is Restore for the HTTP APIs.
func (d *Lifecycle) RestoreJSON(ids []string) any {
	if r := d.Restore(ids...); r != nil {
		return r
	}
	return []RestoreResult{}
}
