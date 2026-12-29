// Package daemon is the live controller: it launches agents in tmux, folds
// hook events and transcripts into the store, and performs actions.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/header"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/limits"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/term"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

type Config struct {
	// TmuxSocket names the deck's tmux server (tmux -L), "agentsterm" when
	// empty. A second deck on one computer (a test instance) sets its own.
	TmuxSocket string `json:"tmuxSocket,omitempty"`
	// ClaudeArgs are appended to every claude launch, e.g. ["--model", "opus"].
	ClaudeArgs []string `json:"claudeArgs"`
	// Codex: mirror Codex app/CLI threads onto the board (default on).
	Codex *bool `json:"codex"`
	// UsageEverySession: the deck's status line is in every Claude
	// account's settings.json, so every session reports its usage limits
	// (Settings, off by default).
	UsageEverySession bool `json:"usageEverySession"`
	// Orca: mirror agents running in the Orca app onto the board (default on).
	Orca *bool `json:"orca"`
	// Herdr: mirror agents running in herdr onto the board (default on).
	Herdr *bool `json:"herdr"`
	// HerdrMachines: also mirror the agents on the machines saved in herdr
	// (herdr machine add), through the herdr CLI and herdr's own SSH (off
	// by default; never on a test deck).
	HerdrMachines *bool `json:"herdrMachines"`
	// Cmux: mirror Claude agents running in cmux onto the board (default on;
	// cmux's socket access must be Automation).
	Cmux *bool `json:"cmux"`
	// CodexWindowHours: threads updated within this many hours are shown (default 6).
	CodexWindowHours float64 `json:"codexWindowHours"`
	// ExitedTTLSeconds: how long exited agents stay visible (0 = 10 min, <0 = forever).
	ExitedTTLSeconds int `json:"exitedTTLSeconds"`
}

type Daemon struct {
	landing agentsvc.Landing // repositories handovers are landing in (handover.go)
	Store   *store.Store
	// Deck is the state the screens show (readmodel/deck): agent titles
	// are kept apart from it, and the tmux headers draw it. nil: the
	// store's agents with no other source.
	Deck     *deck.Model
	Cfg      Config
	Agentctl string // absolute path of this binary, used in hook commands
	// Isolated: a test deck (paths.Separate). It never watches or lists
	// sessions of other apps (Orca, cmux, herdr, Codex, Claude started
	// elsewhere), so nothing it does can reach a real one.
	Isolated bool

	// agents lets one prompt, answer, interrupt or restart at a time reach an
	// agent, from whichever surface it came: the check and the keys happen
	// under it.
	agents agentlock.Locks

	// Audit records each restart's outcome (the audit log); nil: only the log.
	Audit func(model.RestartResult)
	// life runs start, restart, restore, resume and hand over
	// (services/agent) over this daemon's store and locks; built on first
	// use (lifecycle.go).
	life     *agentsvc.Lifecycle
	lifeOnce sync.Once

	mu          sync.Mutex
	scans       sync.WaitGroup // screen reads started by Hook, so tests can wait for them
	lastFocus   time.Time
	iterm       itermLink
	term        terminal.Terminal               // the deck's tmux server; nil: tmux.Adapter
	transcripts sessions.Source                 // what Claude's transcripts report; nil: claude.Source
	rollouts    sessions.Source                 // what Codex's rollout logs report; nil: codex.Source
	reporting   map[string]bool                 // ttys we asked to report focus
	headers     map[string][header.Lines]string // tmux session -> header lines it shows
	codex       codexWatch
	orca        orcaWatch
	herdr       herdrWatch
	cmux        cmuxWatch
	front       string          // tmux session of the focused terminal (last tick)
	panes       map[string]bool // our panes' terminals (last tick)
	panesAt     time.Time
	screens     screenCache // Run's goroutine only
	// lookFailed: tmux listings that failed in a row (Run's goroutine only).
	lookFailed int
	// tmuxQuiet: since when tmux hasn't answered (a failed listing, or Adopt
	// at start), as Unix nanoseconds; 0 while it answers. Run's goroutine
	// writes it; TmuxQuiet reads it from anywhere.
	tmuxQuiet atomic.Int64
	// wasLive: the tmux sessions the last listing that answered had (Run's
	// goroutine only), to tell which ones a dead server took with it.
	wasLive map[string]bool
	// adoptPending: tmux didn't answer when Adopt ran at start; the ticks
	// retry it, and do nothing else until it has run (Run's goroutine only,
	// after Adopt).
	adoptPending bool

	live       liveWatch
	limits     *limits.Book   // usage limits the tools report (limits.go)
	limitsKeep *limits.Keeper // writes them to limits.json
	peers      peerCounter    // messages between Claude sessions (peers.go)
}

func New(st *store.Store, cfg Config, agentctl string) (*Daemon, error) {
	if Files == nil { // serve sets it; without it history.json and the watched lists can't be read
		return nil, errors.New("daemon: no Files to keep history.json, watched.json and offdeck.json in")
	}
	d := &Daemon{Store: st, Cfg: cfg, Agentctl: agentctl}
	b, err := claude.HooksSettings(agentctl)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(paths.HooksFile(), b, 0o600); err != nil {
		return nil, err
	}
	d.freshExitedClocks(time.Now())
	d.startLimits()
	d.startPeers()
	return d, nil
}

// Run reconciles tmux, transcripts and the front iTerm tab once a second,
// until ctx ends.
func (d *Daemon) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	n := 0
	accKey := accountsKey()
	for wait(ctx, 0) {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n++
		if k := accountsKey(); k != accKey { // accounts set up or changed: redraw the dots
			accKey = k
			d.Store.Touch()
		}
		d.tick(n)
	}
}

// wait sleeps for d, or until ctx ends: false then.
func wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// look reads tmux once per tick; a variable so tests can answer for it.
var look = tmux.Look

// lookGrace: after this many tmux listings failed in a row (about 5 s, up
// to about 25 s when each one times out) the log says tmux still doesn't
// answer. A listing that failed (timed out, errored) says nothing about the
// sessions, however long it lasts, so a tick that got one changes nothing:
// no agent is marked exited, open questions stay, and the queue types
// nothing into an agent that only looked idle. Hooks still come in and
// change statuses as they always do; once tmux answers again, the ticks
// read the transcripts and screens from where they left off. tmux
// answering "no server running" is a real answer (nothing is alive) and
// counts at once.
const lookGrace = 5

// trustLook reports whether tick may act on st (a listing that answered),
// counting failed listings in a row in d.lookFailed (Run's goroutine only).
func (d *Daemon) trustLook(st tmux.State) bool {
	if !st.Failed {
		if d.lookFailed > 0 {
			log.Printf("tmux answers again after %d failed listing(s)", d.lookFailed)
		}
		d.lookFailed = 0
		d.tmuxAnswered(true)
		return true
	}
	d.tmuxAnswered(false)
	d.lookFailed++
	switch {
	case d.lookFailed == 1:
		log.Printf("tmux listing failed: agents keep their status")
	case d.lookFailed == lookGrace:
		log.Printf("tmux listing failed %d times in a row: agents keep their status until it answers", lookGrace)
	}
	return false
}

// tmuxAnswered notes whether tmux answered the deck just now: the first
// try it didn't starts the time TmuxQuiet counts, the first that it did
// ends it.
func (d *Daemon) tmuxAnswered(ok bool) {
	if ok {
		d.tmuxQuiet.Store(0)
		return
	}
	d.tmuxQuiet.CompareAndSwap(0, time.Now().UnixNano())
}

// TmuxQuiet is how long tmux hasn't answered the deck (0 while it answers).
// Meanwhile agents keep the status they had and nothing is typed into them;
// GET /admin/v1/system and agentctl doctor say so once it lasts.
func (d *Daemon) TmuxQuiet() time.Duration {
	since := d.tmuxQuiet.Load()
	if since == 0 {
		return 0
	}
	return time.Since(time.Unix(0, since))
}

// tick is one second of Run (n counts them).
func (d *Daemon) tick(n int) {
	if !d.adoptLate() {
		return // tmux hasn't answered since the start: nothing is known yet
	}
	listed := time.Now() // what the listing says holds for agents started before it
	st := look()         // one call, not one per list
	if !d.trustLook(st) {
		return // the listing failed: keep the last view, change nothing
	}
	activity := st.Activity
	d.screens.look(activity, time.Now())
	live := make(map[string]bool, len(activity))
	for name := range activity {
		live[name] = true
	}
	// The focused agent: the session of the most recently active client whose
	// terminal reports focus (tmux focus-events; no AppleScript needed).
	clients := map[string][]tmux.Client{}
	front := ""
	list := st.Clients // most recent first
	d.enableFocusReports(list)
	for _, c := range list {
		clients[c.Session] = append(clients[c.Session], c)
		if front == "" && c.Focused {
			front = c.Session
		}
	}
	d.mu.Lock()
	d.front = front
	d.panes, d.panesAt = st.PaneTTYs, time.Now()
	d.mu.Unlock()
	// Transcripts, subagents and screens are read first, without the store's
	// lock; the lock is held only to fold them in.
	pre := d.readAhead(n, live)
	var died []string
	// vanished: agents whose session was in the last listing and isn't now,
	// whatever their status. A Claude agent is usually exited already: on the
	// hang-up Claude Code runs its SessionEnd hook before the deck sees the
	// server gone. An agent started in the last seconds (a restart between
	// its old session ending and its new one) hasn't vanished.
	var vanished []string
	var gone []sessions.Entry // copies: remember writes history.json after the lock
	d.Store.Each(func(e *sessions.Entry) bool {
		if e.External {
			return false // mirrored by WatchCodex
		}
		r := pre[e.A.ID]
		changed := applyReport(e, r.tail)
		alive := live[e.TmuxName]
		if alive && tmuxActive(*e, activity[e.TmuxName]) && e.MarkActiveStep(activity[e.TmuxName]) {
			changed = true
		}
		young := time.Since(e.A.StartedAt) < 3*time.Second // tmux session still being created
		if !alive && !young && d.wasLive[e.TmuxName] && !e.Sim {
			vanished = append(vanished, e.A.ID)
		}
		switch {
		case !alive && !young && e.A.Status != model.Exited:
			e.Apply(agent.Ended)
			died = append(died, e.A.ID)
			changed = true
		case !alive && e.A.Status == model.Exited && d.leavesBoard(e):
			gone = append(gone, store.Copy(e))
		case alive && e.A.Status == model.Exited:
			e.Apply(agent.Done) // e.g. the daemon restarted while tmux was briefly unreachable
			e.A.Lost = false
			changed = true
		}
		if n%2 == 0 && alive && e.A.Tool == "claude" {
			subs := r.subs
			if !r.subsRead {
				subs = claude.Subagents(e.Transcript, e.RunSince(), time.Now())
			}
			if claude.PutSubagents(e, subs) {
				changed = true
			}
			if claude.FollowSubagents(e) {
				changed = true
			}
			// A turn that ended without its hook (Esc, a restart) ends here;
			// while subagents work, they keep it running (see subagents).
			settled := false
			if !e.Sim && len(e.A.Subagents) == 0 {
				if r.turnRead && r.turnOf == e.Transcript {
					settled = claude.SettleOn(e, time.Now(), r.turn, r.turnOK)
				} else {
					settled = claude.Settle(e, time.Now()) // rare: it changed since readAhead
				}
			}
			if settled {
				changed = true
			}
		} else if !alive && e.A.Subagents != nil {
			e.A.Subagents = nil
			changed = true
		}
		if r := e.A.Status == model.Exited && e.A.Tool == "claude" && e.SessionID != "" && !e.Sim; r != e.A.Resumable {
			e.A.Resumable = r
			changed = true
		}
		attached := len(clients[e.TmuxName]) > 0
		focused := front != "" && front == e.TmuxName
		if lookedAt(e, focused) {
			changed = true
		}
		if attached != e.A.Attached || focused != e.A.Focused {
			e.A.Attached, e.A.Focused = attached, focused
			changed = true
		}
		// Dialogs that fire no hook (workspace trust before SessionStart): read the screen.
		if alive && (e.A.Status == model.Starting || e.Menu) && time.Since(e.A.StartedAt) > 2*time.Second {
			if d.scanMenu(e) {
				changed = true
			}
		} else if alive && e.A.Status == model.Waiting && e.A.Waiting != nil && n%2 == 1 {
			if d.askOnScreen(e) {
				changed = true
			} else if claude.RefineOptions(e.A.Waiting, d.screens.read(e.TmuxName, 40)) {
				// A permission/question prompt whose options we only guessed: read the screen.
				changed = true
			}
		}
		return changed
	})
	for _, e := range gone {
		remember(e)
		d.Store.Remove(e.A.ID)
		log.Printf("removed exited agent %s", e.A.ID)
	}
	// Several agents gone at once and no tmux server left: it crashed or
	// was killed, the agents didn't quit. (One agent quitting is normal,
	// and the server exits by itself after its last session.) Only tmux
	// saying so gets here: a failed listing never does (trustLook). It took
	// every agent it held, those that ran their own end on the way out (a
	// Claude agent's SessionEnd hook) too.
	if crashed := union(died, vanished); len(crashed) >= 2 && !st.Running {
		d.lifecycle().MarkLostAsOf(crashed, listed, "tmux server stopped")
	}
	d.wasLive = live
	d.syncHeaders(live)
}

// union is a's ids, then b's not in a.
func union(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, id := range b {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// ahead is what tick reads of one agent before it takes the store's lock.
type ahead struct {
	tail     sessions.Report
	subs     []model.Subagent
	subsRead bool
	// the turn claude.Settle looks at, read from turnOf
	turn     claude.Turn
	turnOK   bool
	turnRead bool
	turnOf   string
}

// readAhead reads, without the store's lock, what tick folds into each agent
// the deck runs: what its transcript gained, its working subagents and the
// state of its turn (every other tick), and the screens tick will look at
// (kept in d.screens for this tick). An agent that changed in between so that tick needs something not
// read here has it read under the lock, as before; that is rare.
func (d *Daemon) readAhead(n int, live map[string]bool) map[string]ahead {
	out := map[string]ahead{}
	for _, e := range d.Store.Entries() {
		if e.External {
			continue
		}
		a := ahead{tail: d.source().Read(e.Transcript, e.TranscriptTail)}
		alive := live[e.TmuxName]
		if n%2 == 0 && alive && e.A.Tool == "claude" {
			a.subs, a.subsRead = claude.Subagents(e.Transcript, e.RunSince(), time.Now()), true
			if !e.Sim && claude.WouldSettle(e, time.Now()) {
				a.turn, a.turnOK = claude.ReadTurn(e.Transcript)
				a.turnRead, a.turnOf = true, e.Transcript
			}
		}
		switch {
		case alive && (e.A.Status == model.Starting || e.Menu) && time.Since(e.A.StartedAt) > 2*time.Second:
			d.screens.read(e.TmuxName, 0)
		case alive && e.A.Status == model.Waiting && e.A.Waiting != nil && n%2 == 1:
			if e.A.Waiting.Kind == "question" {
				d.screens.read(e.TmuxName, 0)
			}
			d.screens.read(e.TmuxName, 40)
		}
		out[e.A.ID] = a
	}
	return out
}

// tmuxActive reports whether tmux's last-output time counts as activity for
// an agent: only for tools without a transcript (a shell, Codex, Gemini or
// opencode started here), and not the output of starting up (a shell's first
// prompt is not something you did).
func tmuxActive(e sessions.Entry, at time.Time) bool {
	if e.A.Tool == "claude" || e.Transcript != "" || at.IsZero() {
		return false
	}
	return at.Sub(e.A.StartedAt) > startupOutput
}

// startupOutput is how long after an agent starts its output is still just
// the tool starting.
const startupOutput = 10 * time.Second

// enableFocusReports asks every newly seen client terminal to report focus
// changes, so the focused-agent highlight follows tab clicks, not just typing.
func (d *Daemon) enableFocusReports(list []tmux.Client) {
	if d.reporting == nil {
		d.reporting = map[string]bool{}
		tmux.NativeMouse = func() bool { return CurrentMouse() == MouseNative }
		tmux.ServerDefaults() // agents started by an older daemon get them too
	}
	seen := map[string]bool{}
	for _, c := range list {
		seen[c.TTY] = true
		if !d.reporting[c.TTY] {
			if err := term.ReportFocus(c.TTY); err == nil {
				d.reporting[c.TTY] = true
			}
		}
	}
	for t := range d.reporting {
		if !seen[t] {
			delete(d.reporting, t) // detached: ask again if it comes back
		}
	}
}

// subagents reads which of the session's subagents work now (since: when
// its Claude Code process started) and follows them in its status: an agent
// whose main thread is between turns runs while any are left, and is idle
// (unseen) once the last one is done. Call it only while the process lives.
func (d *Daemon) subagents(e *sessions.Entry, since time.Time) bool {
	changed := setSubagents(e, since)
	return claude.FollowSubagents(e) || changed
}

// lookedAt clears unseen when the agent's terminal is the focused one: you
// see what it finished. It reports whether the agent changed.
func lookedAt(e *sessions.Entry, focused bool) bool {
	if !focused || !e.A.Unseen {
		return false
	}
	e.A.Unseen = false
	return true
}

// setSubagents reads the session's working subagents into the agent.
func setSubagents(e *sessions.Entry, since time.Time) bool {
	return claude.PutSubagents(e, claude.Subagents(e.Transcript, since, time.Now()))
}

// leavesBoard: the exited agent e has been on the board, resumable, its
// whole time (exitedTTL) and moves to the history now. Never one that was
// lost with the tmux server, nor one being handed over to another
// machine (MovingTo): its Claude was stopped for the move, and it stays
// until the move is done, cancelled or expires.
func (d *Daemon) leavesBoard(e *sessions.Entry) bool {
	return !e.A.Lost && e.MovingTo == "" && d.exitedTTL() > 0 && time.Since(e.A.StatusSince) > d.exitedTTL()
}

// freshExitedClocks gives each exited agent still within its time on the
// board (exitedTTL) the whole time again, from now: a deck that restarts
// doesn't take an agent off the board sooner than it said. An agent
// stopped for a move that the restart cut keeps its place while the
// machine it went to can still find it there.
func (d *Daemon) freshExitedClocks(now time.Time) {
	ttl := d.exitedTTL()
	if ttl <= 0 {
		return
	}
	d.Store.Each(func(e *sessions.Entry) bool {
		if e.A.Status != model.Exited || e.A.Lost || e.A.StatusSince.IsZero() || now.Sub(e.A.StatusSince) > ttl {
			return false
		}
		e.A.StatusSince = now
		return true
	})
}

// exitedTTL is how long an exited agent stays on the board, resumable, before
// it moves to the history (config exitedTTLSeconds; default 10 min, negative =
// keep until dismissed).
func (d *Daemon) exitedTTL() time.Duration {
	switch {
	case d.Cfg.ExitedTTLSeconds < 0:
		return 0
	case d.Cfg.ExitedTTLSeconds == 0:
		return 10 * time.Minute
	}
	return time.Duration(d.Cfg.ExitedTTLSeconds) * time.Second
}

// askOnScreen follows a question (AskUserQuestion) the agent waits on from
// its screen: answers typed in the terminal move a form along, and a
// question answered or cancelled there closes the prompt (cancelling fires
// no hook). It reports whether the agent changed.
func (d *Daemon) askOnScreen(e *sessions.Entry) bool {
	if e.A.Waiting.Kind != "question" || time.Since(e.A.StatusSince) < formSettle {
		return false // permissions have their own reading; a new dialog may not be drawn yet
	}
	f := claude.ActiveForm(e)
	if f != nil && time.Since(f.Typed) < formSettle {
		return false
	}
	screen := d.screens.read(e.TmuxName, 0)
	if closed, answered := claude.AskClosed(screen); closed {
		if answered {
			e.Apply(agent.Working) // PostToolUse follows
		} else {
			e.Apply(agent.Done) // declined: Claude's turn ends
		}
		return true
	}
	return f != nil && claude.SyncForm(e, screen)
}

// scanMenu turns an on-screen arrow-key menu into a prompt, and clears the
// prompt again once the menu is gone.
func (d *Daemon) scanMenu(e *sessions.Entry) bool {
	title, opts, ok := claude.ParseCursorMenu(d.screens.read(e.TmuxName, 0))
	switch {
	case ok && !e.Menu:
		e.Apply(agent.Asked)
		e.A.Waiting = &model.Prompt{ID: e.NextPromptID(), Kind: "permission", Title: title,
			Context: claude.ShortPath(e.A.Cwd), Options: opts}
		e.Menu = true
		return true
	case !ok && e.Menu:
		e.Menu = false
		if e.A.Status == model.Waiting {
			e.Apply(agent.Launched)
		}
		return true
	}
	return false
}

// Hook folds one Claude Code hook payload into its agent.
func (d *Daemon) Hook(agentID string, body []byte) error {
	var ev claude.Event
	if err := json.Unmarshal(body, &ev); err != nil {
		return err
	}
	if agentID == "" {
		agentID = d.Store.FindBySession(ev.SessionID)
	}
	scan := false
	d.mu.Lock()
	front := d.front
	d.mu.Unlock()
	// What the event needs from the transcript is read first, without the
	// store's lock; the lock is held only to fold it in.
	var read claude.HookRead
	if cur, ok := d.Store.Get(agentID); ok {
		read = claude.ReadForHook(cur, ev)
	}
	if !d.Store.Update(agentID, func(e *sessions.Entry) bool {
		var changed bool
		changed, scan = claude.ApplyRead(e, ev, read)
		lookedAt(e, front != "" && front == e.TmuxName) // finished while you were watching it
		return changed
	}) {
		return apperrors.ErrAgentNotFound
	}
	if scan {
		// The dialog renders a moment after the hook fires.
		d.scans.Add(1)
		go func() {
			defer d.scans.Done()
			for _, wait := range []time.Duration{250 * time.Millisecond, 900 * time.Millisecond} {
				time.Sleep(wait)
				e, ok := d.Store.Get(agentID)
				if !ok || e.A.Waiting == nil {
					continue
				}
				screen := d.capture(e, 40) // outside the store's lock
				d.Store.Update(agentID, func(e *sessions.Entry) bool {
					return e.A.Waiting != nil && claude.RefineOptions(e.A.Waiting, screen)
				})
			}
		}()
	}
	return nil
}

// Create starts a new agent in a detached tmux session and returns its id.
func (d *Daemon) Create(o controller.CreateOpts) (string, error) { return d.lifecycle().Create(o) }

// state is the deck's state, as the screens show it.
func (d *Daemon) state() model.State {
	if d.Deck != nil {
		return d.Deck.Snapshot()
	}
	return deck.New(d.Store).Snapshot()
}

// formSettle is how long Claude Code takes to redraw a form after a key; the
// screen isn't checked against the deck's step before that.
const formSettle = 1500 * time.Millisecond

// Locks is the daemon's per-agent locks: the bus holds the agent's lock
// for Answer, Interrupt, Dismiss and Resume, and the daemon takes the same
// lock for prompts and restarts.
func (d *Daemon) Locks() *agentlock.Locks { return &d.agents }

var (
	_ controller.Controller        = (*Daemon)(nil)
	_ controller.Locker            = (*Daemon)(nil)
	_ controller.HeldPrompter      = (*Daemon)(nil)
	_ controller.CleanHeldPrompter = (*Daemon)(nil)
)

// Answer types the chosen option into the agent's terminal. The caller holds
// the agent's lock (the bus does).
func (d *Daemon) Answer(id, promptID, key string) error {
	return d.stampActive(id, d.answer(id, promptID, key))
}

// stampActive logs an answer or interrupt sent from the deck as the agent's
// latest activity, when it went through.
func (d *Daemon) stampActive(id string, err error) error {
	if err == nil {
		now := time.Now().UTC()
		d.Store.Update(id, func(e *sessions.Entry) bool { return e.MarkActive(now) })
	}
	return err
}

func (d *Daemon) answer(id, promptID, key string) error {
	if e, ok := d.Store.Get(id); ok {
		if t, h, ok := d.appOf(e); ok {
			return d.answerInApp(t, h, id, promptID, key)
		}
	}
	if e, ok := d.Store.Get(id); ok && e.External {
		return externalErr(e)
	}
	// A question form: check the screen still shows the step the deck asked.
	var screen string
	if e, ok := d.Store.Get(id); ok && claude.ActiveForm(&e) != nil && time.Since(e.Form.Typed) > formSettle {
		screen, _ = d.tmuxTerm().Capture(tmuxHandle(e), 0)
	}
	var tmuxName string
	var label string
	var keys []terminal.Key
	var form bool
	text := key
	err := errors.New("")
	ok := d.Store.Update(id, func(e *sessions.Entry) bool {
		p := e.A.Waiting
		var o model.Option
		if o, err = agent.CheckTypedAnswer(e.A.Status, p, promptID, key); err != nil {
			return false
		}
		label = o.Label
		if f := claude.ActiveForm(e); f != nil {
			if screen != "" && claude.SyncForm(e, screen) {
				err = apperrors.ErrStalePrompt // answered in the terminal meanwhile: show where it is now
				return true
			}
			t, k, valid := claude.FormKeys(f, key)
			if !valid {
				err = apperrors.ErrBadKey
				return false
			}
			err, tmuxName, form, text, keys = nil, e.TmuxName, true, t, asKeys(k)
			return false
		}
		err, tmuxName = nil, e.TmuxName
		if e.Menu {
			idx := 0
			for i, o := range p.Options {
				if o.Key == key {
					idx = i
				}
			}
			for range p.Options {
				keys = append(keys, terminal.Up)
			}
			for i := 0; i < idx; i++ {
				keys = append(keys, terminal.Down)
			}
			keys = append(keys, terminal.Enter)
		}
		return false
	})
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	if err != nil {
		return err
	}
	err = d.tmuxTerm().Send(terminal.Handle{ID: tmuxName}, text, keys...)
	if err != nil {
		return err
	}
	log.Printf("answered %s prompt %s with option %s", id, promptID, key)
	d.Store.Update(id, func(e *sessions.Entry) bool {
		if e.A.Waiting == nil || e.A.Waiting.ID != promptID {
			return false
		}
		if form && claude.ActiveForm(e) != nil {
			claude.AdvanceForm(e, key)
			return true
		}
		e.Apply(agent.AfterAnswer(label, e.Menu))
		e.Menu = false
		return true
	})
	return nil
}

// Interrupt sends Esc, which stops Claude's current turn. The caller holds
// the agent's lock (the bus does).
func (d *Daemon) Interrupt(id string) error {
	return d.stampActive(id, d.interrupt(id))
}

func (d *Daemon) interrupt(id string) error {
	e, ok := d.Store.Get(id)
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	if t, h, ok := d.appOf(e); ok {
		return t.Send(h, "", terminal.Escape)
	}
	if e.External {
		return externalErr(e)
	}
	if err := d.tmuxTerm().Send(tmuxHandle(e), "", terminal.Escape); err != nil {
		return err
	}
	d.Store.Update(id, func(e *sessions.Entry) bool {
		if agent.EscapeStops(e.A.Status) {
			e.Apply(agent.Done)
			return true
		}
		return false
	})
	return nil
}

// Focus shows the agent's terminal on the Mac.
func (d *Daemon) Focus(id string) error {
	e, ok := d.Store.Get(id)
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	if t, h, ok := d.appOf(e); ok {
		return d.focusInApp(t, h, e)
	}
	if e.External && e.A.Tool == "claude" {
		return d.focusLive(e)
	}
	if e.External {
		return d.focusExternal(e)
	}
	if e.A.Status == model.Exited {
		return errors.New("agent has exited")
	}
	d.mu.Lock()
	if time.Since(d.lastFocus) < 500*time.Millisecond { // double taps
		d.mu.Unlock()
		return nil
	}
	d.lastFocus = time.Now()
	d.mu.Unlock()
	d.Store.Update(id, func(e *sessions.Entry) bool {
		was := e.A.Unseen
		e.A.Unseen = false
		return was
	})

	all := tmux.ClientList() // most recently active first
	var own *tmux.Client
	for i := range all {
		if all[i].Session == e.TmuxName && (own == nil || all[i].Focused && !own.Focused) {
			own = &all[i]
		}
	}
	switch mode := CurrentTerm(); mode {
	case TermTmux:
		// One-tab workflow: show the agent in the terminal used last.
		var front *tmux.Client
		for i := range all {
			if all[i].Focused {
				front = &all[i]
				break
			}
		}
		if front == nil && len(all) > 0 {
			front = &all[0]
		}
		if front != nil {
			if front.Session != e.TmuxName {
				if err := tmux.SwitchClient(front.TTY, e.TmuxName); err != nil {
					return fmt.Errorf("focus: %v", err)
				}
			}
			if err := term.StealFocus(front.TTY); err != nil {
				return fmt.Errorf("focus: %v", err)
			}
			log.Printf("focus %s [tmux]: %s switched to it", id, front.TTY)
			return nil
		}
	default: // TermITerm, TermWindow
		if own != nil {
			how := "window"
			if mode == TermITerm {
				// Select the agent's tab and pane through iTerm's API…
				how = "tab selected"
				if err := d.iterm.selectTTY(own.TTY); err != nil {
					how = "window only (" + err.Error() + ")"
				}
			}
			// …and StealFocus brings the window up (also a hidden hotkey window).
			if err := term.StealFocus(own.TTY); err != nil {
				return fmt.Errorf("focus: %v", err)
			}
			log.Printf("focus %s [%s]: %s, %s", id, mode, own.TTY, how)
			return nil
		}
	}
	return fmt.Errorf("not open in any terminal — run `agentctl attach %s` once", id)
}

// Dismiss forgets an agent; a live one is stopped first.
func (d *Daemon) Dismiss(id string) error {
	e, ok := d.Store.Get(id)
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	if _, _, ok := d.appOf(e); ok {
		d.hideInApp(e) // off the deck until it's active again; it keeps running in its app
		return nil
	}
	if e.External && e.A.Tool == "claude" {
		d.removeLive(e) // off the deck; the session keeps running
		return nil
	}
	if e.External {
		d.hideExternal(e)
		return nil
	}
	if e.A.Status != model.Exited {
		_ = d.tmuxTerm().Kill(tmuxHandle(e))
	}
	remember(e)
	if e.Sim && e.Transcript != "" {
		_ = os.Remove(e.Transcript)
	}
	d.Store.Remove(id)
	return nil
}

// Adopt checks the agents read back from agents.json against their tmux
// sessions: gone ones are exited (lost, with the whole server gone). If
// tmux doesn't answer (it hangs, the listing fails), the agents keep the
// status they were saved with, and Run's ticks try again until a listing
// succeeds; until then they change nothing. Call it before Run.
func (d *Daemon) Adopt() {
	if err := d.lifecycle().Adopt(); err != nil {
		d.adoptPending = true
		d.tmuxAnswered(false)
		log.Printf("tmux didn't answer at start (%v): agents keep their saved status until it does", err)
	}
}

// adoptLate retries Adopt from a tick while it is pending (Run's goroutine
// only): true once it ran.
func (d *Daemon) adoptLate() bool {
	if !d.adoptPending {
		return true
	}
	if err := d.lifecycle().Adopt(); err != nil {
		d.tmuxAnswered(false)
		return false
	}
	d.adoptPending = false
	d.tmuxAnswered(true)
	log.Printf("tmux answers: agents checked against their sessions")
	return true
}

func shellJoin(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}
