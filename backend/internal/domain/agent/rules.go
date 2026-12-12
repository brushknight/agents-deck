// Package agent holds the rules for one agent on the deck: when it takes a
// prompt, what a valid answer to its question is, and when it can be
// restarted. The rules are pure functions over plain values: the daemon, the
// demo and the tests give them what they know of an agent, and act on the
// answer.
package agent

import (
	"errors"
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// The rule errors. Their sentences are what callers read, over HTTP, Deck
// Link and MCP; application/apperrors re-exports them.
var (
	// Sending a prompt.
	ErrBusy     = errors.New("the agent is working on a turn: wait until it is idle, or send with interrupt to stop it first")
	ErrAsking   = errors.New("the agent is waiting on a question: answer it instead (or send with interrupt to dismiss the question first)")
	ErrStarting = errors.New("the agent is still starting: try again in a few seconds")
	ErrExited   = errors.New("the agent has exited: resume it first")
	// ErrReadOnly: the deck can't type into the session (it runs in another
	// terminal or app). The errors that wrap it say why.
	ErrReadOnly = errors.New("the deck can't type into this session")

	// Answering a question.
	ErrStalePrompt = errors.New("prompt changed")
	ErrBadKey      = errors.New("not an option of the current prompt")
)

// Send is how a prompt goes in.
type Send int

const (
	// Wait: only into an agent that is idle.
	Wait Send = iota
	// Interrupt: a working agent is stopped first, an open question dismissed.
	Interrupt
	// Ahead: typed in while the agent works, so the tool's own queue takes it.
	// An open question still refuses it: the text would answer the question.
	Ahead
)

// Target is what the prompt rule needs to know of an agent.
type Target struct {
	Status model.Status
	Tool   string // claude, codex, ...: picks the read-only sentence
	// Trusted: the status is kept up to date (a Claude agent the deck
	// started, an agent in an app that reports it, a demo agent). Other
	// tools show "running" until they exit, so only exited counts for them.
	Trusted bool
	// ReadOnly: the deck can't type into it (it runs in another terminal, or
	// in an app the deck can't type through).
	ReadOnly bool
}

// CanTakePrompt says whether the agent takes a prompt sent this way now.
// With no error, stop says it has to be interrupted first.
func CanTakePrompt(t Target, how Send) (stop bool, err error) {
	if t.ReadOnly {
		return false, readOnly(t.Tool)
	}
	switch {
	case t.Status == model.Exited:
		return false, ErrExited
	case !t.Trusted:
		return how == Interrupt, nil
	case t.Status == model.Starting:
		return false, ErrStarting
	case t.Status == model.Waiting:
		if how != Interrupt {
			return false, ErrAsking
		}
		return true, nil
	case t.Status == model.Running:
		switch how {
		case Ahead:
			return false, nil
		case Interrupt:
			return true, nil
		}
		return false, ErrBusy
	}
	return false, nil
}

// readOnly says why the deck can't type into a session it doesn't run.
func readOnly(tool string) error {
	if tool == "claude" {
		return fmt.Errorf("%w: this session runs in another terminal, and nothing can type into another app's terminal; start agents from the deck (agentctl new, or start_agent over MCP) to give them tasks", ErrReadOnly)
	}
	return fmt.Errorf("%w: this is a Codex app session; give it tasks in the Codex app", ErrReadOnly)
}

// CheckAnswer checks an answer against the question the agent has open: the
// answer must be to that question (promptID), while the agent still waits on
// it, and key must be one of its options. It returns the option chosen.
func CheckAnswer(status model.Status, open *model.Prompt, promptID, key string) (model.Option, error) {
	if status != model.Waiting || open == nil || open.ID != promptID {
		return model.Option{}, ErrStalePrompt
	}
	for _, o := range open.Options {
		if o.Key == key {
			return o, nil
		}
	}
	return model.Option{}, ErrBadKey
}

// NoSession: a restart resumes the agent's conversation; without one it
// fails before touching the agent, and never starts a new one.
const NoSession = "no session to resume"

// Restartable is what the restart rule needs to know of an agent.
type Restartable struct {
	Status    model.Status
	Tool      string
	External  bool   // not started by the deck
	Lost      bool   // its session is gone
	Sim       bool   // a simulated agent
	SessionID string // the conversation a restart resumes
}

// CanRestart says why an agent can't be restarted on the same conversation
// ("" when it can). A restart reloads the agent's connectors and tools; only
// agents the deck started, with a conversation it can resume, qualify, and by
// default only idle ones. force lets a working agent or one waiting on a
// question be restarted too. needSession: the agent must have a conversation
// to resume (false in the demo, whose agents are simulated).
func CanRestart(r Restartable, force, needSession bool) (why string) {
	switch {
	case r.External:
		return "not started by the deck (a watched session)"
	case r.Tool == "shell":
		return "a shell has no conversation to resume"
	case r.Tool == "codex":
		return "the deck can't resume Codex yet"
	case r.Tool != "claude":
		return "only Claude agents can be restarted"
	case needSession && r.Sim:
		return "a simulated agent"
	case needSession && r.SessionID == "":
		return NoSession
	}
	if r.Status == model.Exited || r.Lost {
		return "ended: agentctl resume brings it back"
	}
	if force {
		return ""
	}
	switch r.Status {
	case model.Running:
		return "busy: working (--force restarts it anyway)"
	case model.Waiting:
		return "busy: waiting on a question (--force restarts it anyway)"
	case model.Starting:
		return "busy: starting"
	}
	return ""
}
