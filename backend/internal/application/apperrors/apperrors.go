// Package apperrors holds every error a transport can see, so a transport
// imports one package. The rule errors are declared in the domain, beside the
// rule that returns them, and re-exported here.
package apperrors

import (
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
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
