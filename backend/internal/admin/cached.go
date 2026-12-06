package admin

import (
	"math"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// Settings the service reads often, kept in memory: "stuck after"
// (config.json "stuckAfter", minutes; 0 turns it off), how many days of
// traffic files to keep ("trafficDays") and whether messages between Claude
// sessions count as traffic ("countMessages").
const (
	MinStuckAfter  = 5    // minutes
	MaxStuckAfter  = 1440 // a day
	MinTrafficDays = 1
	MaxTrafficDays = 3650 // ten years
)

// cachedSetting is one setting from config.json, read once and then kept in
// memory: every snapshot asks for "stuck after".
type cachedSetting[T any] struct {
	from func(cfg map[string]any) T // its value in config.json, or the default

	once sync.Once
	mu   sync.Mutex
	v    T
}

// get is the setting now, read from cfg the first time.
func (s *cachedSetting[T]) get(cfg func() map[string]any) T {
	s.once.Do(func() {
		v := s.from(cfg())
		s.mu.Lock()
		s.v = v
		s.mu.Unlock()
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.v
}

// set keeps v after config.json changed.
func (s *cachedSetting[T]) set(v T) {
	s.once.Do(func() {})
	s.mu.Lock()
	s.v = v
	s.mu.Unlock()
}

// intFrom reads a whole number; a missing or bad value is def.
func intFrom(key string, def int, valid func(int) bool) func(map[string]any) int {
	return func(cfg map[string]any) int {
		v, ok := cfg[key].(float64)
		if !ok || v != math.Trunc(v) || !valid(int(v)) {
			return def
		}
		return int(v)
	}
}

// boolFrom reads a switch; a missing or bad value is def.
func boolFrom(key string, def bool) func(map[string]any) bool {
	return func(cfg map[string]any) bool {
		if v, ok := cfg[key].(bool); ok {
			return v
		}
		return def
	}
}

func validStuckMinutes(m int) bool { return m == 0 || m >= MinStuckAfter && m <= MaxStuckAfter }
func validTrafficDays(d int) bool  { return d >= MinTrafficDays && d <= MaxTrafficDays }

// cachedSettings holds the settings kept in memory.
type cachedSettings struct {
	stuck, traffic *cachedSetting[int]
	messages       *cachedSetting[bool]
}

func newCachedSettings() *cachedSettings {
	return &cachedSettings{
		stuck:    &cachedSetting[int]{from: intFrom("stuckAfter", int(store.DefaultStuckAfter/time.Minute), validStuckMinutes)},
		traffic:  &cachedSetting[int]{from: intFrom("trafficDays", traffic.DefaultDays, validTrafficDays)},
		messages: &cachedSetting[bool]{from: boolFrom("countMessages", true)},
	}
}

// settings is the admin's cached settings, made on first use.
func (a *Admin) settings() *cachedSettings {
	a.cacheOnce.Do(func() { a.cache = newCachedSettings() })
	return a.cache
}

// StuckAfter is the "stuck after" setting as a duration (0: off).
func (a *Admin) StuckAfter() time.Duration {
	return time.Duration(a.settings().stuck.get(a.readConfig)) * time.Minute
}

// TrafficDays is how many days of traffic files to keep.
func (a *Admin) TrafficDays() int { return a.settings().traffic.get(a.readConfig) }

// CountMessages is the setting "Count messages between sessions".
func (a *Admin) CountMessages() bool { return a.settings().messages.get(a.readConfig) }
