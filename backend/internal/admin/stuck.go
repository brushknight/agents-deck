package admin

import (
	"math"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/store"
)

// The "stuck after" setting (config.json "stuckAfter", in minutes): how long
// an agent may work or wait with no status change before the deck calls it
// stuck. 0 turns it off.
const (
	MinStuckAfter = 5    // minutes
	MaxStuckAfter = 1440 // a day
)

// stuckCache keeps the setting in memory: every snapshot asks for it.
type stuckCache struct {
	once sync.Once
	mu   sync.Mutex
	min  int
}

// StuckAfter is the "stuck after" setting as a duration (0: off).
func (a *Admin) StuckAfter() time.Duration {
	a.stuck.once.Do(func() {
		m := stuckMinutes(a.readConfig())
		a.stuck.mu.Lock()
		a.stuck.min = m
		a.stuck.mu.Unlock()
	})
	a.stuck.mu.Lock()
	defer a.stuck.mu.Unlock()
	return time.Duration(a.stuck.min) * time.Minute
}

// setStuckMinutes updates the cached setting after config.json changed.
func (a *Admin) setStuckMinutes(m int) {
	a.stuck.once.Do(func() {})
	a.stuck.mu.Lock()
	a.stuck.min = m
	a.stuck.mu.Unlock()
}

// stuckMinutes reads the setting from config.json (default 30).
func stuckMinutes(cfg map[string]any) int {
	v, ok := cfg["stuckAfter"].(float64)
	if !ok || v != math.Trunc(v) || !validStuckMinutes(int(v)) {
		return int(store.DefaultStuckAfter / time.Minute)
	}
	return int(v)
}

func validStuckMinutes(m int) bool { return m == 0 || m >= MinStuckAfter && m <= MaxStuckAfter }
