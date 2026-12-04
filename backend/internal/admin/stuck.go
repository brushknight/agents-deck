package admin

import (
	"math"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/teams"
	"github.com/brushknight/agents-deck/backend/internal/traffic"
)

// Number settings the service reads often, kept in memory: "stuck after"
// (config.json "stuckAfter", minutes; 0 turns it off) and how many days of
// traffic files to keep (config.json "trafficDays").
const (
	MinStuckAfter  = 5    // minutes
	MaxStuckAfter  = 1440 // a day
	MinTrafficDays = 1
	MaxTrafficDays = 3650 // ten years
)

// intSetting is one whole-number setting from config.json, read once and
// then kept in memory: every snapshot asks for "stuck after".
type intSetting struct {
	key   string
	def   int
	valid func(int) bool

	once sync.Once
	mu   sync.Mutex
	v    int
}

// get is the setting now, read from cfg the first time.
func (s *intSetting) get(cfg func() map[string]any) int {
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
func (s *intSetting) set(v int) {
	s.once.Do(func() {})
	s.mu.Lock()
	s.v = v
	s.mu.Unlock()
}

// from reads the setting from config.json; a missing or bad value is the default.
func (s *intSetting) from(cfg map[string]any) int {
	v, ok := cfg[s.key].(float64)
	if !ok || v != math.Trunc(v) || !s.valid(int(v)) {
		return s.def
	}
	return int(v)
}

func validStuckMinutes(m int) bool { return m == 0 || m >= MinStuckAfter && m <= MaxStuckAfter }
func validTrafficDays(d int) bool  { return d >= MinTrafficDays && d <= MaxTrafficDays }

// cachedSettings holds the number settings kept in memory.
type cachedSettings struct {
	stuck, traffic *intSetting
}

func newCachedSettings() *cachedSettings {
	return &cachedSettings{
		stuck:   &intSetting{key: "stuckAfter", def: int(teams.DefaultStuckAfter / time.Minute), valid: validStuckMinutes},
		traffic: &intSetting{key: "trafficDays", def: traffic.DefaultDays, valid: validTrafficDays},
	}
}

// settings is the admin's cached number settings, made on first use.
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
