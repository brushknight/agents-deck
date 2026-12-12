// Package apperrors holds every error a transport can see, so a transport
// imports one package. The rule errors are declared in the domain, beside the
// rule that returns them, and re-exported here.
package apperrors

import (
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// ErrAgentNotFound: no agent with that id is on the deck.
var ErrAgentNotFound = errors.New("no such agent")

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
