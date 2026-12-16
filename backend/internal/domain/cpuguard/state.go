package cpuguard

import "time"

// State is the guard in GET /admin/v1/system ("cpu").
type State struct {
	Available bool       `json:"available"`       // the CPU can be read
	Why       string     `json:"why,omitempty"`   // when not
	Percent   float64    `json:"percent"`         // the last minute (the last 5 s until there is a minute)
	Busy      bool       `json:"busy"`            // over the limit for the window, not calm since
	Since     *time.Time `json:"since,omitempty"` // when busy: when the CPU went over the limit
	Limit     int        `json:"limit"`           // the limit in use now
	LimitFrom string     `json:"limitFrom"`       // where it comes from: "limit", "schedule" or "override"
	Block     string     `json:"block,omitempty"` // "schedule": the block, "Mon 09:00-18:00"
	Until     *time.Time `json:"until,omitempty"` // when the limit next changes by itself
	Next      int        `json:"next,omitempty"`  // the limit then
	By        string     `json:"by,omitempty"`    // "override": who picked it
	SetAt     *time.Time `json:"setAt,omitempty"` // "override": when
	Scheduled bool       `json:"scheduled"`       // the schedule is on
	For       string     `json:"for"`
	Hold      bool       `json:"hold"`           // queued prompts are held now
	Held      int        `json:"held"`           // queued prompts waiting because of the guard
	Released  bool       `json:"released"`       // Send them now: nothing is held until the CPU is calm
	Peak      *Peak      `json:"peak,omitempty"` // the busiest minute today
	Slowed    []string   `json:"slowed"`         // ids of the agents in background mode (Slower)
	ByYou     []string   `json:"slowedByYou"`    // those of them slowed with Slow it, not by the guard
}
