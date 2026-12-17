package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/orca"
)

// orcaWatch mirrors agents running in the Orca app onto the board: status
// from Orca (its own agent hooks), numbers from the agent's transcript, and
// focus / answer / interrupt through Orca's terminals.
type orcaWatch struct {
	mu     sync.Mutex
	client orcaAPI
	hidden map[string]int64 // pane key -> the agent's updatedAt when you hid it
}

// orcaAPI is what the deck asks of Orca (orca.Client; a fake in tests).
type orcaAPI interface {
	Read() (orca.Snapshot, error)
	Screen(handle string) (string, error)
	Send(handle, text string, enter bool) error
	Switch(handle string) error
	Front() error
}

func orcaAgentID(pane string) string {
	sum := sha256.Sum256([]byte("orca:" + pane))
	return "o" + hex.EncodeToString(sum[:])[:5]
}

// WatchOrca polls Orca every 2 seconds while it runs (no-op when it isn't
// installed, or with "orca": false in config.json).
func (d *Daemon) WatchOrca(ctx context.Context) {
	if d.Isolated { // a test deck: never other apps' sessions
		return
	}
	if d.Cfg.Orca != nil && !*d.Cfg.Orca {
		return
	}
	bin := orca.Bin()
	if bin == "" {
		return
	}
	d.orca.mu.Lock()
	d.orca.client = orca.Client{Bin: bin}
	d.orca.mu.Unlock()
	logged := ""
	for {
		if !orca.Running() {
			d.syncOrca(orca.Snapshot{})
		} else if snap, err := d.orcaClient().Read(); err != nil {
			if err.Error() != logged {
				log.Printf("orca: %v", err)
				logged = err.Error()
			}
		} else {
			logged = ""
			d.syncOrca(snap)
		}
		if !wait(ctx, 2*time.Second) {
			return
		}
	}
}

func (d *Daemon) orcaClient() orcaAPI {
	d.orca.mu.Lock()
	defer d.orca.mu.Unlock()
	return d.orca.client
}

type orcaRow struct {
	a orca.Agent
	w orca.Worktree
	t orca.Terminal
}

func (d *Daemon) syncOrca(snap orca.Snapshot) {
	terms := map[string]orca.Terminal{}
	for _, t := range snap.Terminals {
		terms[t.PaneKey()] = t
	}
	d.orca.mu.Lock()
	hidden := d.orca.hidden
	d.orca.mu.Unlock()
	want := map[string]orcaRow{}
	for _, w := range snap.Worktrees {
		for _, a := range w.Agents {
			t, ok := terms[a.PaneKey]
			if !ok || !t.Connected {
				continue // its terminal is gone or asleep
			}
			if h, ok := hidden[a.PaneKey]; ok && h >= a.UpdatedAt {
				continue
			}
			want[orcaAgentID(a.PaneKey)] = orcaRow{a, w, t}
		}
	}
	for _, e := range d.Store.Entries() {
		if e.OrcaPane != "" {
			if _, ok := want[e.A.ID]; !ok {
				d.Store.Remove(e.A.ID)
			}
		}
	}
	for id, r := range want {
		if _, ok := d.Store.Get(id); !ok {
			e := &sessions.Entry{External: true, Session: sessions.Orca(r.t.Handle, r.a.PaneKey)}
			e.A = model.Agent{ID: id, Tool: orcaTool(r.a.AgentType), External: true, App: "orca", Status: model.Idle,
				Title: orcaTitle(r), Cwd: r.w.Path, Folder: filepath.Base(r.w.Path), Branch: orcaBranch(r.w.Branch)}
			d.Store.AddSince(e, orca.StateSince(r.a)) // idle since Orca says, not since the deck (re)started
		}
		// A new question: its options are on the agent's screen (Orca sends
		// only a one-line summary of the tool call). Read it outside the lock.
		var screen string
		if cur, ok := d.Store.Get(id); ok && (r.a.State == "blocked" || r.a.State == "waiting") && cur.OrcaTurn != r.a.StateStartedAt {
			screen, _ = d.orcaClient().Screen(r.t.Handle)
		}
		session := d.orcaSession(r.w.Path)
		rep := orca.Report{Agent: r.a, Terminal: r.t.Handle, Title: orcaTitle(r), Branch: orcaBranch(r.w.Branch),
			SessionID: session.SessionID, Transcript: session.Transcript, Screen: screen}
		// The transcript too, as it will be once the session is set below.
		if cur, ok := d.Store.Get(id); ok && cur.A.Tool == "claude" {
			path, tail := cur.Transcript, cur.TranscriptTail
			if session.SessionID != "" && cur.SessionID != session.SessionID {
				path, tail = session.Transcript, sessions.TranscriptTail{}
			}
			rep.Tail = d.source().Read(path, tail)
		}
		d.Store.Update(id, rep.Apply)
	}
}

// orcaSession is the Claude session running in an Orca worktree, from
// Claude Code's own list (for the transcript), when exactly one runs there.
func (d *Daemon) orcaSession(path string) claude.Live {
	d.live.mu.Lock()
	defer d.live.mu.Unlock()
	var found claude.Live
	n := 0
	for _, l := range d.live.reported {
		if l.Cwd == path {
			found, n = l, n+1
		}
	}
	if n != 1 {
		return claude.Live{}
	}
	return found
}

func orcaTool(agentType string) string {
	switch t := strings.ToLower(agentType); {
	case strings.Contains(t, "claude"):
		return "claude"
	case strings.Contains(t, "codex"):
		return "codex"
	case strings.Contains(t, "gemini"):
		return "gemini"
	case strings.Contains(t, "opencode"):
		return "opencode"
	case t == "" || t == "unknown":
		return "claude"
	default:
		return t
	}
}

// orcaTitle names an Orca agent after its tab, as Orca shows it: the tab's
// title without the glyphs an agent puts in front ("✳ "), unless that is only
// the agent's or the shell's own name. Then the workspace names it.
func orcaTitle(r orcaRow) string {
	if t := tabTitle(r.t.Title); t != "" {
		return t
	}
	if r.w.DisplayName != "" {
		return r.w.DisplayName
	}
	return filepath.Base(r.w.Path)
}

func orcaBranch(b string) string { return strings.TrimPrefix(b, "refs/heads/") }

// ---- actions --------------------------------------------------------------

// orcaHide keeps an Orca agent off the board until it's active again.
func (d *Daemon) orcaHide(e sessions.Entry) {
	d.orca.mu.Lock()
	if d.orca.hidden == nil {
		d.orca.hidden = map[string]int64{}
	}
	d.orca.hidden[e.OrcaPane] = time.Now().UnixMilli()
	d.orca.mu.Unlock()
	d.Store.Remove(e.A.ID)
}

// tabTitle is a terminal title worth showing as the agent's name: leading
// glyphs and spaces dropped, "" when it only names the program.
func tabTitle(s string) string {
	s = strings.TrimSpace(strings.TrimLeftFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}))
	switch strings.ToLower(s) {
	case "", "claude", "claude code", "codex", "opencode", "zsh", "bash", "fish", "sh", "-zsh", "-bash", "node":
		return ""
	}
	return redact.Clip(s, 80) // redacted before the cut: a shell can put a command line in the title
}
