// Package apperrors holds every error a transport can see, so a transport
// imports one package. The rule errors are declared in the domain, beside the
// rule that returns them, and re-exported here.
package apperrors

import (
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// ErrAgentNotFound: no agent with that id is on the deck.
var ErrAgentNotFound = errors.New("no such agent")

// The bus refused a command before it ran: the caller's scope doesn't
// cover it, or it works on this computer only and came in from the network.
// The error the bus returns says who and what (bus.RefusedError).
var (
	ErrForbidden = errors.New("not allowed")
	ErrLocalOnly = errors.New("on this computer only")
)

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
