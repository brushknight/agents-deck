// Package limits keeps the usage limits Claude Code and Codex report about
// their own accounts (the rules are domain/limits), on the clock, and in
// limits.json so they survive a restart of the service.
package limits

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/limits"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func pct(v float64) int { return limits.Percent(v) }

// Book is the domain's Book on a clock. Safe for concurrent use.
type Book struct {
	Now func() time.Time // tests set it; nil: time.Now

	b limits.Book
}

func (b *Book) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// Claude records a status line report from the Claude account in place.
func (b *Book) Claude(place string, sl limits.StatusLine, at time.Time) bool {
	return b.b.Claude(place, sl, at)
}

// Codex records a token_count report from the Codex home in place.
func (b *Book) Codex(place string, rl limits.CodexRateLimits, at time.Time) bool {
	return b.b.Codex(place, rl, at)
}

// Hit records a limit hit, until its reset time.
func (b *Book) Hit(tool, place string, h limits.Hit, at time.Time) bool {
	return b.b.Hit(tool, place, h, at, b.now())
}

// State is every set now, named (limits.Book.State).
func (b *Book) State(name func(tool, place string) string) []model.Limits {
	return b.b.State(name, b.now())
}
