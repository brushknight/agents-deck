// Package apperrors holds every error a transport can see, so a transport
// imports one package. The rule errors are declared in the domain, beside the
// rule that returns them, and re-exported here.
package apperrors

import (
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// ErrAgentNotFound: no agent with that id is on the deck.
var ErrAgentNotFound = errors.New("no such agent")

// ErrAgentHeld: another action on the agent (a prompt being typed, a
// restart) still held it when the command gave up waiting. Nothing ran.
var ErrAgentHeld = errors.New("the agent is busy with another action: try again in a moment")

// Prompts and the queue (services/queue): what this deck can't do, a
// queued prompt that isn't there, and a full queue.
var (
	ErrNoPrompts   = errors.New("sending prompts is not available here")
	ErrNoTypeAhead = errors.New("typing ahead is not available here")
	ErrNoQueue     = errors.New("queueing prompts is not available here")
	ErrNoQueueHere = errors.New("no such queued prompt")
	ErrNoQueued    = errors.New("no such queued prompt: it was sent or cancelled already")
	ErrQueueFull   = queue.ErrFull
)

// The bus refused a command before it ran: the caller's scope doesn't
// cover it, or it works on this computer only and came in from the network.
// The error the bus returns says who and what (bus.RefusedError).
var (
	ErrForbidden = errors.New("not allowed")
	ErrLocalOnly = errors.New("on this computer only")
)

// Kinds of refusal a service says in its own words (With): the request
// can't be done as asked (ErrInvalid, below), can't be done now, can't be
// done here, or names something that isn't there.
var (
	ErrConflict    = errors.New("not now")
	ErrUnavailable = errors.New("not available")
	ErrMissing     = errors.New("not there")
)

// With is an error of kind (one of the errors here) that reads text.
func With(kind error, text string) error { return &saidError{kind, text} }

type saidError struct {
	kind error
	text string
}

func (e *saidError) Error() string { return e.text }
func (e *saidError) Unwrap() error { return e.kind }

// Refusal is a management API command its service turned down: the status
// the API answers (an HTTP status, as the audit log keeps them) and why, in
// the words the API has always used. WithJob: the answer names the job in
// the way. The firmware and settings services answer these.
type Refusal struct {
	Status  int
	Reason  string
	Job     string
	WithJob bool
}

func (r *Refusal) Error() string { return r.Reason }

// Refuse is a refusal with its status and reason.
func Refuse(status int, reason string) error { return &Refusal{Status: status, Reason: reason} }

// InTheWay is a refusal that names the job in the way.
func InTheWay(status int, reason, job string) error {
	return &Refusal{Status: status, Reason: reason, Job: job, WithJob: true}
}

// The agent rules (domain/agent).
var (
	ErrAgentBusy     = agent.ErrBusy
	ErrAgentAsking   = agent.ErrAsking
	ErrAgentStarting = agent.ErrStarting
	ErrAgentExited   = agent.ErrExited
	ErrReadOnly      = agent.ErrReadOnly
	ErrStalePrompt   = agent.ErrStalePrompt
	ErrBadKey        = agent.ErrBadKey
)

// ErrPromptInFlight: a now prompt while the prompt typed in just before
// hasn't started its turn yet. It is a kind of ErrAgentBusy (409).
var ErrPromptInFlight error = inFlight{}

type inFlight struct{}

func (inFlight) Error() string {
	return "a prompt sent just before hasn't started its turn yet: send with queue to have this one go after it, or wait until that turn ends"
}
func (inFlight) Unwrap() error { return ErrAgentBusy }

// ErrNoBootloader: the board never answered in its download mode (the
// flasher port's; the admin page turns it into the "hold BOOT" help).
var ErrNoBootloader = flasher.ErrNoBootloader

// The update rules (domain/update): this copy is updated some other way, or
// this build has no release key.
var (
	ErrNotSelfUpdating = updaterule.ErrNotSelfUpdating
	ErrNoReleaseKey    = updaterule.ErrNoReleaseKey
)

// The device service's errors (services/device).
var (
	// ErrNoListener: devices can't pair while the network listener is off.
	ErrNoListener = errors.New("the network listener is off (deviceAddr in config.json)")
	// ErrBadPairingCode: no code like that, or it ran out.
	ErrBadPairingCode = errors.New("pairing code expired or wrong: run `agentctl pair` again")
	// ErrUnknownDevice: no device or token by that name.
	ErrUnknownDevice = devices.ErrUnknown
)

// ErrInvalid and ErrRefused say how a request failed, for a transport to
// answer: what was sent is wrong, or it isn't allowed. An error of either
// kind keeps its own sentence; errors.Is finds the kind.
var (
	ErrInvalid = errors.New("invalid")
	ErrRefused = errors.New("refused")
)

// ErrTypedPartly: typing a prompt failed after its text went in (Enter
// didn't go), so the text may sit in the agent's input box. A prompt
// refused before any key has no such kind.
var ErrTypedPartly = errors.New("typed in part")

// TypedPartly marks err as ErrTypedPartly.
func TypedPartly(err error) error { return kindError{err, ErrTypedPartly} }

// Invalid marks err as ErrInvalid.
func Invalid(err error) error { return kindError{err, ErrInvalid} }

// Refused marks err as ErrRefused.
func Refused(err error) error { return kindError{err, ErrRefused} }

type kindError struct{ err, kind error }

func (e kindError) Error() string   { return e.err.Error() }
func (e kindError) Unwrap() []error { return []error{e.err, e.kind} }
