// Package sessions is the port the harness sources report through: what an
// agent's session does (started, a turn began, it asks, it ended), read from
// Claude's hooks and transcripts, Codex's rollout logs, and the apps that run
// agents (Orca, herdr, cmux). A source keeps an agent's Entry up to
// date; it never needs the store, which holds the entries and decides what
// is shown.
package sessions

import (
	"strconv"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Entry is one agent as the deck keeps it: the wire view (A) and the
// bookkeeping behind it. The harness sources (claude, codex, the apps) keep it up to
// date through its methods and fields; the store holds it and decides what
// is shown.
type Entry struct {
	A              model.Agent `json:"agent"`
	SessionID      string      `json:"sessionId"`          // Claude session uuid
	Transcript     string      `json:"transcript"`         // Claude JSONL path, learned from hooks
	Sim            bool        `json:"sim,omitempty"`      // simulated agent (agentctl sim): never resumable, no history
	TitleSet       bool        `json:"titleSet,omitempty"` // the user named it (-t): never auto-renamed
	Account        string      `json:"account,omitempty"`  // the Claude account the deck started it in ("" = see its transcript)
	CustomTitle    string      `json:"-"`                  // Claude's custom-title (/rename), from the transcript
	External       bool        `json:"-"`                  // mirrored from another app (Codex, Orca, herdr, cmux); never persisted
	Background     bool        `json:"-"`                  // shown running only because its subagents work (its main thread is between turns)
	WaitBackground bool        `json:"-"`                  // the open prompt is a subagent's, asked while the main thread was between turns
	WaitAgent      string      `json:"-"`                  // …and that subagent's id
	RunStart       time.Time   `json:"-"`                  // when Claude Code last started or resumed the session (SessionStart)
	CompactToIdle  bool        `json:"-"`                  // the running compaction started between turns: idle again after it
	LiveTTY        string      `json:"-"`                  // a watched hand-started session: its terminal
	LiveAttach     string      `json:"-"`                  // a watched background session: its `claude attach` id
	MovingTo       string      `json:"-"`                  // the machine it is being handed over to, while that export holds: never taken off the board meanwhile

	// Where it runs and how far the deck has read its transcript, one part
	// per adapter (session.go). Its fields read as the entry's own
	// (e.TmuxName, e.Offset).
	Session

	// The "Needs you" grid (attention.go). AttnHome is the spot it had last
	// (1..16, 0 = none), kept while it is away and across restarts.
	AttnHome int       `json:"attnHome,omitempty"`
	Attn     Attention `json:"-"` // its place in the grid's turn, kept by the store (store/attention.go)

	// The reply so far of the turn in progress (e.Answer, e.AnswerID,
	// e.AnswerAt) is part of the transcript's tail (session.go).
	PromptN int         `json:"promptN"`
	Menu    bool        `json:"-"`              // current prompt is an arrow-key menu, not numbered
	Form    *agent.Form `json:"form,omitempty"` // the open question form, walked one step at a time

	// How long it ran on WorkDay (YYYY-MM-DD, this computer's clock), up to
	// its last status change (worked.go).
	WorkDay string        `json:"workDay,omitempty"`
	Worked  time.Duration `json:"worked,omitempty"`

	// Rank and project, set by hand or by an agent (rank.go). Rank: nil is
	// the default (DefaultRank). ProjectID: set only when ProjectSet; then
	// "" is no project, else the project with that id, whatever the folder.
	Rank       *int   `json:"rank,omitempty"`
	ProjectSet bool   `json:"projectSet,omitempty"`
	ProjectID  string `json:"projectId,omitempty"`
}

// Attention is an entry's place in the "Needs you" grid's turn. Only the
// store reads or changes it (store/attention.go).
type Attention struct {
	On      bool      // on the grid now (in a spot, or waiting for one)
	Joined  time.Time // when it came on the grid
	LeaveAt time.Time // stopped needing you: leaves then (zero: not leaving)
}

// NextPromptID returns a fresh id for a new blocking prompt.
func (e *Entry) NextPromptID() string {
	e.PromptN++
	return "p" + strconv.Itoa(e.PromptN)
}

// DisplayTitle picks the name shown on tiles: a name the user gave (-t), else a
// rename inside Claude (unless it is just the folder name — older launches set
// that), else Claude's own session title, else the folder.
func (e *Entry) DisplayTitle() string {
	switch {
	case e.TitleSet && e.A.Title != "":
		return e.A.Title
	case e.CustomTitle != "" && e.CustomTitle != e.A.Folder:
		return e.CustomTitle
	case e.A.AITitle != "":
		return e.A.AITitle
	case e.A.Folder != "":
		return e.A.Folder
	}
	return e.A.Title
}

// Apply moves the agent to the status that follows ev (agent.Apply). Every
// status change in the deck goes through it; SetStatus stays for building
// fixtures in tests.
func (e *Entry) Apply(ev agent.Event) { e.SetStatus(agent.Apply(e.A.Status, ev)) }

// ApplyAt is Apply for a change that happened at at, by the clock of the
// app or transcript that reports it: an agent the deck takes on again after
// a restart keeps the time its status really started. A zero time, or one
// still to come, is now.
func (e *Entry) ApplyAt(ev agent.Event, at time.Time) {
	e.SetStatusAt(agent.Apply(e.A.Status, ev), at)
}

// SetStatus sets the status, stamping statusSince only on a real change.
func (e *Entry) SetStatus(s model.Status) { e.SetStatusAt(s, time.Time{}) }

// SetStatusAt is SetStatus for a change that happened at at (ApplyAt). An
// app's time never takes the stamp back before the current one: the queue
// waits for it to move on. Now (a zero at) is taken as it is, so a stamp
// left ahead of the clock (the clock stepped back) can't freeze it.
func (e *Entry) SetStatusAt(s model.Status, at time.Time) {
	if e.A.Status != s {
		app := !at.IsZero()
		if at = SinceAt(at); app && at.Before(e.A.StatusSince) {
			at = e.A.StatusSince
		}
		e.endStretch(at)
		e.A.Status = s
		e.A.StatusSince = at
	}
	if s != model.Waiting {
		e.A.Waiting = nil
		e.Form = nil
	}
	if s != model.Error {
		e.A.Error = nil
	}
	if s != model.Running {
		e.A.Activity = nil
		e.Background = false
	}
	if s != model.Waiting {
		e.WaitBackground, e.WaitAgent = false, ""
	}
}

// SinceAt is at as a status time: in UTC, and now when it is zero or still
// to come (another clock may run a little ahead).
func SinceAt(at time.Time) time.Time {
	if now := time.Now(); at.IsZero() || at.After(now) {
		return now.UTC()
	}
	return at.UTC()
}

// RunSince is when the agent's current Claude Code process started, as far
// as is known: subagents launched before it belong to an earlier run.
func (e *Entry) RunSince() time.Time {
	if e.RunStart.After(e.A.StartedAt) {
		return e.RunStart
	}
	return e.A.StartedAt
}

// MarkActive records activity at t (a message sent to the agent or received
// from it) when t is newer than what is known. A known time never moves back,
// so re-reading a transcript after a restart can't make an agent look older,
// and nothing stamps "now" for activity it didn't see.
func (e *Entry) MarkActive(t time.Time) bool {
	if t.IsZero() || !t.After(e.A.LastActive) {
		return false
	}
	e.A.LastActive = t.UTC()
	return true
}

// ActiveStep is how far a polled source (an app's status, tmux) must move
// the last-active time before it counts as a change: an agent at work would
// otherwise change, and be sent to every screen, every second.
const ActiveStep = 30 * time.Second

// MarkActiveStep is MarkActive for polled sources: it moves the time only
// in ActiveStep steps.
func (e *Entry) MarkActiveStep(t time.Time) bool {
	if t.Sub(e.A.LastActive) < ActiveStep {
		return false
	}
	return e.MarkActive(t)
}

// An agent's rank: 0 to 100, every agent 50 until it is set (agents from
// before ranks included). Equal ranks mean the same level, nothing more:
// get_hierarchy reads links down the ranks, and an agent edits the links and
// ranks of agents ranked below it. The map's lines follow positions.
const (
	MinRank     = 0
	MaxRank     = 100
	DefaultRank = 50
)

// RankOf is e's rank (DefaultRank until it is set).
func (e *Entry) RankOf() int {
	if e.Rank == nil {
		return DefaultRank
	}
	return *e.Rank
}

// Restartable is what the restart rule (agent.CanRestart) reads of an entry.
func (e *Entry) Restartable() agent.Restartable {
	return agent.Restartable{
		Status:    e.A.Status,
		Tool:      e.A.Tool,
		External:  e.External || e.A.External,
		Lost:      e.A.Lost,
		Sim:       e.Sim,
		SessionID: e.SessionID,
	}
}
