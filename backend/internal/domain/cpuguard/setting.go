// Package cpuguard holds the CPU guard's rules: the setting and its weekly
// schedule, when the computer is busy and when it is calm again, and which
// agent's processes go in background mode and which come out. It reads no
// clock and touches no process: the readings and the slow-down action are
// passed in (infrastructure/cpuguard and internal/infrastructure/proc).
package cpuguard

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Clearing busy: the CPU must be ClearGap points under the limit for
// ClearFor. The gap stops it flapping around the limit.
const (
	ClearGap = 10
	ClearFor = time.Minute
)

// Every is how often the guard looks at the meter.
const Every = 5 * time.Second

// Setting is config.json "cpuGuard".
type Setting struct {
	On    bool   `json:"on"`    // watch the CPU
	Limit int    `json:"limit"` // percent of the whole computer (100: every core), 60 to 95
	For   string `json:"for"`   // how long over the limit: "1m", "2m" or "5m"
	Hold  bool   `json:"hold"`  // while busy, hold queued prompts (starting agents is never held)
	Slow  bool   `json:"slow"`  // while busy, run the heaviest agent in background mode (macOS; Slower)
	// Schedule: other limits for parts of the week; Limit for the rest.
	Schedule Schedule `json:"schedule"`
	// Override: a limit picked by hand, until the schedule's next change
	// (or a time given). nil: none.
	Override *Override `json:"override,omitempty"`
}

// Default is the setting when config.json has none.
func Default() Setting {
	return Setting{On: true, Limit: 80, For: "2m", Hold: true, Slow: true, Schedule: Schedule{Blocks: []Block{}}}
}

// Windows are the lengths For may take.
var Windows = []string{"1m", "2m", "5m"}

// Check says what is wrong with a setting given to PATCH /admin/v1/settings.
func (s Setting) Check() error {
	if s.Limit < 60 || s.Limit > 95 {
		return errors.New("cpuGuard.limit must be 60 to 95")
	}
	if !slices.Contains(Windows, s.For) {
		return errors.New(`cpuGuard.for must be "1m", "2m" or "5m"`)
	}
	if err := s.Schedule.Check(); err != nil {
		return err
	}
	if o := s.Override; o != nil {
		if err := CheckLimit(o.Limit); err != nil {
			return fmt.Errorf("cpuGuard.override.limit %v", err)
		}
		if o.Until.IsZero() {
			return errors.New("cpuGuard.override.until: when it ends")
		}
	}
	return nil
}

// Window is For as a duration.
func (s Setting) Window() time.Duration {
	d, err := time.ParseDuration(s.For)
	if err != nil {
		return 2 * time.Minute
	}
	return d
}

// FromConfig reads config.json's "cpuGuard" value (as decoded into a map):
// keys left out keep their defaults, and a limit or window out of range
// falls back to the default one.
func FromConfig(v any) Setting {
	s := Default()
	if v != nil {
		b, _ := json.Marshal(v)
		_ = json.Unmarshal(b, &s)
	}
	return s.Normal()
}

// Normal puts a limit or window out of range back to the default.
func (s Setting) Normal() Setting {
	d := Default()
	if s.Limit < 60 || s.Limit > 95 {
		s.Limit = d.Limit
	}
	if err := (Setting{Limit: s.Limit, For: s.For}).Check(); err != nil {
		s.For = d.For
	}
	// A schedule edited by hand into something wrong is not followed.
	if s.Schedule.Blocks == nil {
		s.Schedule.Blocks = []Block{}
	}
	if s.Schedule.Check() != nil {
		s.Schedule.On = false
	}
	if o := s.Override; o != nil && (CheckLimit(o.Limit) != nil || o.Until.IsZero()) {
		s.Override = nil
	}
	return s
}
