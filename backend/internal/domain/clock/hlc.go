// Package clock is the workspace's clock: a hybrid logical clock (HLC) per
// machine, and the skew between two machines' wall clocks.
//
// No machine of a workspace is primary, so no machine's clock is the true
// one. Shared state (projects, links, map, settings: later PRs) is written
// on any machine and merged by "last writer wins", and "last" needs an order
// that every machine agrees on. Wall clocks alone don't give one: they step
// back (NTP), and two machines' clocks differ. A logical counter alone
// doesn't say when something happened. An HLC is both (Kulkarni et al.,
// "Logical Physical Clocks", 2014):
//
//   - Wall is the largest wall time this machine has seen, its own or in a
//     timestamp from another machine, so it never goes back (across
//     restarts too, with Persist).
//   - Logical counts events within the same Wall, so two events on one
//     machine never share a timestamp.
//   - Node is the machine's name: two machines can make the same Wall and
//     Logical, and the name breaks that tie the same way everywhere.
//
// So a timestamp made after another one was seen is always later than it,
// and Wall stays close to real time (within the skew between machines).
package clock

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// MaxAhead is how far ahead of this machine's wall clock a timestamp from
// another machine may be and still move this clock forward. A machine whose
// clock is a day ahead (a dead battery, a wrong time zone setting) would
// otherwise drag every machine's clock a day ahead with it, for good: an HLC
// never goes back. Same as the point where the shared feed pauses for that
// machine (brief section 2).
const MaxAhead = 5 * time.Minute

// ErrTooFarAhead: a timestamp from another machine is more than MaxAhead
// ahead of this machine's wall clock. It is not taken in.
var ErrTooFarAhead = errors.New("clock: timestamp too far ahead of this machine's clock")

// Timestamp is one HLC reading. Its JSON is what goes between machines.
type Timestamp struct {
	Wall    int64  `json:"wall"`    // Unix milliseconds: whole milliseconds are plenty next to network delays
	Logical uint32 `json:"logical"` // events within the same Wall
	Node    string `json:"node"`    // the machine that made it: breaks ties
}

// IsZero: no timestamp (a machine from before clocks).
func (t Timestamp) IsZero() bool { return t == Timestamp{} }

// Time is Wall as a time.
func (t Timestamp) Time() time.Time { return time.UnixMilli(t.Wall) }

// Compare orders timestamps the same way on every machine: by Wall, then
// Logical, then Node. -1 when t is earlier than u, 0 when equal, +1 later.
func (t Timestamp) Compare(u Timestamp) int {
	switch {
	case t.Wall != u.Wall:
		return cmp(t.Wall, u.Wall)
	case t.Logical != u.Logical:
		return cmp(t.Logical, u.Logical)
	case t.Node < u.Node:
		return -1
	case t.Node > u.Node:
		return 1
	}
	return 0
}

// Before is t.Compare(u) < 0.
func (t Timestamp) Before(u Timestamp) bool { return t.Compare(u) < 0 }

func (t Timestamp) String() string {
	return fmt.Sprintf("%s+%d@%s", t.Time().UTC().Format("2006-01-02T15:04:05.000Z"), t.Logical, t.Node)
}

func cmp[T int64 | uint32](a, b T) int {
	if a < b {
		return -1
	}
	return 1
}

// HLC is one machine's clock. Safe for use from any goroutine.
type HLC struct {
	node string
	wall func() time.Time // the machine's wall clock (tests: a stepped one)

	mu      sync.Mutex
	last    Timestamp
	save    func(ceiling int64) error // Persist's; nil: not kept across restarts
	ceiling int64                     // the last ceiling saved: every reading so far has a smaller Wall
}

// SaveAhead is how far ahead of the current reading the ceiling Persist
// keeps is set. A larger one writes less often (once per SaveAhead while the
// clock follows real time); after a restart the clock starts at the ceiling,
// up to SaveAhead ahead of the wall clock until real time catches up.
const SaveAhead = time.Minute

// New is the clock of the machine called node, reading wall: the machine's
// wall clock (time.Now on a deck; a stepped clock in tests).
func New(node string, wall func() time.Time) *HLC {
	return &HLC{node: node, wall: wall}
}

// Persist keeps the clock from going back across restarts. The clock isn't
// saved on every reading: a ceiling is, SaveAhead past the reading that
// needed it, and save is called again only when a reading reaches it. So
// every reading ever made has a Wall under the last saved ceiling, and a
// clock started from it (saved, from the last run; 0 for none) makes only
// later readings, even if the wall clock stepped back meanwhile or a clock
// ahead of it had been taken in. save is called with the clock's lock held,
// before the reading is returned; when it fails, the reading is still
// returned and the next one tries again. Call it before the first reading.
func (c *HLC) Persist(saved int64, save func(ceiling int64) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if saved > c.last.Wall {
		c.last = Timestamp{Wall: saved, Node: c.node}
	}
	c.ceiling, c.save = saved, save
}

// Ahead is how far the clock's readings are ahead of the wall clock now: 0
// while it follows real time; more after it took in a clock ahead of this
// one, or ran on a wall clock that was ahead and was put right since.
func (c *HLC) Ahead() time.Duration {
	pt := c.wall().UnixMilli()
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(0, time.Duration(c.last.Wall-pt)*time.Millisecond)
}

// tick is the reading after (wall, logical) in the same millisecond, or the
// next millisecond when the counter is full: a reading never wraps to an
// earlier one, whatever counter another machine sent.
func tick(wall int64, logical uint32) (int64, uint32) {
	if logical == math.MaxUint32 {
		return wall + 1, 0
	}
	return wall, logical + 1
}

// set makes t the last reading, saving a new ceiling first when t reached
// the old one (Persist). c.mu held.
func (c *HLC) set(wall int64, logical uint32) Timestamp {
	c.last = Timestamp{Wall: wall, Logical: logical, Node: c.node}
	if c.save != nil && wall >= c.ceiling {
		next := wall + SaveAhead.Milliseconds()
		if c.save(next) == nil {
			c.ceiling = next
		}
	}
	return c.last
}

// Now is a timestamp for an event on this machine (something written, or a
// message sent). Each one is later than every timestamp this clock made or
// took in before, even when the wall clock stepped back (and across
// restarts, with Persist).
func (c *HLC) Now() Timestamp {
	pt := c.wall().UnixMilli()
	c.mu.Lock()
	defer c.mu.Unlock()
	if pt > c.last.Wall {
		return c.set(pt, 0)
	}
	return c.set(tick(c.last.Wall, c.last.Logical)) // wall clock behind or still: count instead
}

// Node is the machine this clock stamps for: the Node of every timestamp
// it makes.
func (c *HLC) Node() string { return c.node }

// Restore takes in a timestamp this machine already keeps (an entry of the
// shared feed read back after a restart), so every later reading is after
// it. Unlike Observe there is no MaxAhead check: the timestamp was made here
// or checked when it came in, and a wall clock that stepped back since must
// not let a new write order before what is already kept.
func (c *HLC) Restore(t Timestamp) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.Wall > c.last.Wall || (t.Wall == c.last.Wall && t.Logical > c.last.Logical) {
		c.set(t.Wall, t.Logical)
	}
}

// Observe takes in a timestamp from another machine (in a message it sent)
// and returns a timestamp for receiving it: later than both the remote one
// and everything this clock made before. A remote timestamp more than
// MaxAhead ahead of this machine's wall clock is not taken in: Observe
// returns ErrTooFarAhead and a plain Now.
func (c *HLC) Observe(remote Timestamp) (Timestamp, error) {
	pt := c.wall().UnixMilli()
	if remote.Wall-pt > MaxAhead.Milliseconds() {
		return c.Now(), ErrTooFarAhead
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.last
	switch wall := max(l.Wall, remote.Wall, pt); {
	case wall == l.Wall && wall == remote.Wall:
		return c.set(tick(wall, max(l.Logical, remote.Logical))), nil
	case wall == l.Wall:
		return c.set(tick(wall, l.Logical)), nil
	case wall == remote.Wall:
		return c.set(tick(wall, remote.Logical)), nil
	default: // this machine's wall clock is ahead of both
		return c.set(wall, 0), nil
	}
}
