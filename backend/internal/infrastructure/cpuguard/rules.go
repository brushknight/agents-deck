package cpuguard

import (
	"encoding/json"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// The weekly schedule and the slow-down rules are domain/cpuguard's, under
// the names they had here.

type (
	Schedule  = cpuguard.Schedule
	Block     = cpuguard.Block
	Override  = cpuguard.Override
	Effective = cpuguard.Effective
	// Priority puts a process in background mode, or takes it out: the
	// port, with proc.Priority on macOS.
	Priority = cpuguard.Priority
)

// Days are the names a block's days take, Monday first.
var Days = cpuguard.Days

const (
	MaxBlocks    = cpuguard.MaxBlocks
	FromLimit    = cpuguard.FromLimit
	FromSchedule = cpuguard.FromSchedule
	FromOverride = cpuguard.FromOverride
	MaxOverride  = cpuguard.MaxOverride
)

// CheckLimit says what is wrong with a limit: 60 to 95, in fives.
func CheckLimit(n int) error { return cpuguard.CheckLimit(n) }

// Patch applies PATCH /admin/v1/settings' "cpuGuard" (cpuguard.Patch).
func Patch(s Setting, raw json.RawMessage, now time.Time) (Setting, error) {
	return cpuguard.Patch(s, raw, now)
}

const (
	SlowEvery = cpuguard.SlowEvery
	SlowCap   = cpuguard.SlowCap
	SlowFrom  = cpuguard.SlowFrom
	ByGuard   = cpuguard.ByGuard
	ByYou     = cpuguard.ByYou
)

// Errors of SlowNow and FullSpeed.
var (
	ErrCantSlow   = cpuguard.ErrCantSlow
	ErrNotBusy    = cpuguard.ErrNotBusy
	ErrNoTerminal = cpuguard.ErrNoTerminal
	ErrNotSlowed  = cpuguard.ErrNotSlowed
)
