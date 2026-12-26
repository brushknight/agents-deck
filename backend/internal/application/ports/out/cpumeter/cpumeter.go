// Package cpumeter is the port for the CPU page (GET /admin/v1/cpu and
// its buttons): how much CPU the service and its helpers use, the whole
// machine's use, who uses it most, and the CPU guard and background mode
// the page drives. internal/infrastructure/proc and infrastructure/cpuguard are the
// adapters; the shapes here are what the page reads, byte for byte.
package cpumeter

import (
	"fmt"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// Helper is one helper program's share.
type Helper struct {
	Program string        `json:"program"`
	Runs    int           `json:"runs"`
	CPU     time.Duration `json:"-"`
	Percent float64       `json:"percent"` // of one core, over the report's span
}

// Span is the use over one span of time, in percent of one core.
type Span struct {
	Minutes  float64  `json:"minutes"`
	Percent  float64  `json:"percent"`  // the service and its helpers
	Service  float64  `json:"service"`  // the service itself
	Children float64  `json:"children"` // its helpers, all of them
	Helpers  []Helper `json:"helpers"`  // the helpers it runs with a time limit, biggest first
}

// Line is the span in one line, for the log.
func (s Span) Line() string {
	var top []string
	for i, h := range s.Helpers {
		if i == 4 {
			break
		}
		top = append(top, fmt.Sprintf("%s %.1f%% (%d runs)", h.Program, h.Percent, h.Runs))
	}
	line := fmt.Sprintf("%.1f%% over %.0f min (service %.1f%%, helpers %.1f%%)", s.Percent, s.Minutes, s.Service, s.Children)
	if len(top) > 0 {
		line += ": " + strings.Join(top, ", ")
	}
	return line
}

// Report is what GET /admin/v1/cpu answers.
type Report struct {
	Budget float64 `json:"budget"`
	Last1  *Span   `json:"last1,omitempty"`
	Last10 *Span   `json:"last10,omitempty"`
	Last60 *Span   `json:"last60,omitempty"`
	Since  *Span   `json:"sinceStart"`

	Machine *Machine `json:"machine,omitempty"` // the whole computer (MachineMeter)
	Top     *Top     `json:"top,omitempty"`     // who uses it, when asked (TopUsers)
}

// Machine is how busy the whole computer is, in percent of all its cores.
type Machine struct {
	Available bool     `json:"available"`        // there is a reading from the last 15 s
	Why       string   `json:"why,omitempty"`    // when not available
	Cores     int      `json:"cores"`            // logical cores
	Now       float64  `json:"now"`              // the last 5 s
	Last1     *float64 `json:"last1,omitempty"`  // the last minute, once there is a minute of readings
	Last2     *float64 `json:"last2,omitempty"`  // 2 minutes
	Last10    *float64 `json:"last10,omitempty"` // 10 minutes
}

// User is one user of the machine's CPU: a deck agent, the deck itself,
// or any other program.
type User struct {
	Kind      string  `json:"kind"`            // "agent", "deck" or "program"
	Name      string  `json:"name"`            // the agent's title, "agents deck", or the program
	Agent     string  `json:"agent,omitempty"` // the agent's id
	Percent   float64 `json:"percent"`         // of the whole machine, as Machine
	Processes int     `json:"processes"`
	// Commands: for an agent, what on its terminal uses the most, by
	// program (the build or test it runs, more often than the agent
	// itself), at most three. Omitted for the others.
	Commands []Command `json:"commands,omitempty"`
}

// Command is one program on an agent's terminal and its share of the CPU.
type Command struct {
	Name    string  `json:"name"`
	Percent float64 `json:"percent"` // of the whole machine
}

// Top is who uses the machine's CPU, biggest first.
type Top struct {
	Available bool   `json:"available"`
	Why       string `json:"why,omitempty"` // when not available
	Users     []User `json:"users"`
}

// Meter is the CPU as the page reads it.
type Meter interface {
	// Counts: this service counts its CPU use.
	Counts() bool
	// Report is how much CPU the service and its helpers use, and the
	// whole machine's use, while it Counts.
	Report() Report
	// Top is the n biggest users of the machine's CPU; false: this service
	// doesn't list them.
	Top(n int) (Top, bool)
}

// Guard is the CPU guard (infrastructure/cpuguard).
type Guard interface {
	// Release is Send them now: queued prompts are held no more until the
	// computer is calm again.
	Release() bool
	// State is the guard now; false while it is off.
	State() (cpuguard.State, bool)
}

// Slower is background mode for agents while the computer is busy
// (infrastructure/cpuguard): Slow it, and Full speed.
type Slower interface {
	SlowNow(id string) error
	FullSpeed(id string) error
}
