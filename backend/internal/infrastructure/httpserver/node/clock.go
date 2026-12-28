package node

// Clocks between machines.
//
// Protocol decision: the hello carries the clock. Every heartbeat is a
// GET /node/v1/hello, and its answer carries two readings of the answering
// machine's time:
//
//   - Clock, its HLC. The dialer takes it into its own HLC, so every
//     timestamp it makes afterwards orders after everything the other
//     machine had made by then.
//   - Wall, its wall clock. The dialer measures the skew between the two
//     wall clocks from it (clock.Skew: the request's midpoint against the
//     reading). Not from the HLC: an HLC that took in a clock ahead of its
//     own stays ahead until real time catches up, so it would go on showing
//     a skew after the clocks were put right, and show it on the wrong
//     machine.
//
// Only the answer carries a clock, not the request: each machine of a pair
// dials the other (link.go), so each one measures the skew on its own
// heartbeat, every 10 seconds, and needs nothing from the other side. A
// machine that only receives (a one-way link) has no measure; it shows
// nothing rather than a guess. A machine from before clocks sends no clock:
// its skew is unknown, and it is never warned about.
//
// No machine's clock is the right one (no machine is primary), so the
// warning names both: the fix is automatic date and time on each.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// clockFile keeps the clock's ceiling across restarts (clock.HLC.Persist),
// in the data folder: {"ceiling": <Unix milliseconds>}. Written about once
// a minute while the clock follows real time (clock.SaveAhead), atomically.
const clockFile = "clock.json"

type clockSaved struct {
	Ceiling int64 `json:"ceiling"`
}

// HLC is this machine's hybrid logical clock, reading the manager's wall
// clock (SetClock steps it in tests). Made on first use, unless SetHLC
// gave one (OpenHLC); with a data folder (Dir), it starts from the ceiling
// the last run saved and keeps saving it, so its readings never go back
// across a restart either.
func (m *Manager) HLC() *clock.HLC {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if m.hlc == nil {
		m.hlc = OpenHLC(m.Name, m.Dir, m.clock)
	}
	return m.hlc
}

// SetHLC has the manager use h as this machine's clock (one OpenHLC made
// before the manager, for the shared feed). Call it before the manager
// runs.
func (m *Manager) SetHLC(h *clock.HLC) {
	m.lmu.Lock()
	m.hlc = h
	m.lmu.Unlock()
}

// OpenHLC is the hybrid logical clock of the machine called name, reading
// the wall clock now. With a data folder dir, it starts from the ceiling
// the last run saved in clock.json there and keeps saving it.
func OpenHLC(name, dir string, now func() time.Time) *clock.HLC {
	h := clock.New(name, now)
	if dir == "" {
		return h
	}
	path := filepath.Join(dir, clockFile)
	var saved clockSaved
	if err := filestore.ReadJSONKeep(path, &saved); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Set aside or unreadable: start from the wall clock, and say so.
		log.Printf("node: %s: %v; the clock starts from the wall clock", clockFile, briefErr(err))
	}
	h.Persist(saved.Ceiling, func(ceiling int64) error {
		b, _ := json.Marshal(clockSaved{Ceiling: ceiling})
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := filestore.Write(path, b); err != nil {
			log.Printf("node: %s not saved: %v", clockFile, briefErr(err))
			return err
		}
		return nil
	})
	return h
}

// hello is what this machine says in GET /node/v1/hello: its name, version,
// CA, a fresh reading of its clocks and where it listens (addresses.go).
func (m *Manager) hello() Hello {
	now := m.clock()
	m.lmu.Lock()
	if m.started.IsZero() { // a hello before Run: Run keeps this one
		m.started = now
	}
	started := m.started
	m.lmu.Unlock()
	h := Hello{Name: m.Name, Version: m.Version, Fingerprint: m.CA.Fingerprint(),
		Clock: m.HLC().Now(), Wall: now.UnixMilli(), Started: started.UnixMilli(), View: m.viewable()}
	if m.Announce != nil {
		h.Addresses = cleanAddresses(m.Announce())
	}
	return h
}

// noteClock takes in the clocks a machine sent in its hello (h), answered
// between sent and received by this machine's wall clock. It logs once
// when a warning starts and once when it ends: the skew over
// clock.WarnSkew (until under clock.ClearSkew), and the machine's clock
// readings refused for being more than clock.MaxAhead ahead.
func (m *Manager) noteClock(name string, h Hello, sent, received time.Time, rtt time.Duration) {
	if h.Clock.IsZero() || h.Wall == 0 { // a machine from before clocks
		m.lmu.Lock()
		p := m.peer(name)
		p.skewKnown, p.skewed, p.refused = false, false, 0
		m.lmu.Unlock()
		return
	}
	// A reading more than clock.MaxAhead ahead is not taken in: it would
	// drag this machine's clock along for good. Its wall clock may be right
	// by now (a date wrong at start, fixed since), so the skew shows
	// nothing: the refusal is a warning of its own.
	var refused time.Duration
	if _, err := m.HLC().Observe(h.Clock); errors.Is(err, clock.ErrTooFarAhead) {
		refused = h.Clock.Time().Sub(m.clock())
	} else if err != nil {
		log.Printf("node: %s's clock: %v", name, err)
	}
	skew := clock.Skew(sent, received, time.UnixMilli(h.Wall))
	m.lmu.Lock()
	p := m.peer(name)
	was, wasRefused := p.skewed, p.refused > 0
	skewed := clock.Skewed(skew, rtt, was)
	p.skew, p.skewKnown, p.skewed, p.refused = skew, true, skewed, refused
	m.lmu.Unlock()
	switch {
	case skewed && !was:
		log.Printf("node: %s's clock is %s (warned over %s): turn on automatic date and time on both machines",
			name, clock.Words(skew), clock.WarnSkew)
	case !skewed && was:
		log.Printf("node: %s's clock agrees with this machine's again", name)
	}
	switch {
	case refused > 0 && !wasRefused:
		log.Printf("node: %s's clock readings are %s ahead of this machine's clock, more than %s: not taken in until real time catches up (its date was wrong at some point)",
			name, clock.Span(refused), clock.MaxAhead)
	case refused == 0 && wasRefused:
		log.Printf("node: %s's clock readings are taken in again", name)
	}
}

// ClockFacts is this machine's clock against the others' (GET
// /admin/v1/system, agentctl doctor): for each machine whose hello carried
// a clock, how far its wall clock is from this one's and whether its
// readings were refused; and how far this machine's own readings are ahead
// of its wall clock.
func (m *Manager) ClockFacts() deckfacts.ClockFacts {
	f := deckfacts.ClockFacts{Ahead: m.HLC().Ahead()}
	m.lmu.Lock()
	defer m.lmu.Unlock()
	for name, p := range m.peers {
		if p.skewKnown {
			f.Peers = append(f.Peers, deckfacts.PeerClock{Machine: name, Skew: p.skew, RTT: p.rtt, Skewed: p.skewed, Refused: p.refused})
		}
	}
	sort.Slice(f.Peers, func(i, j int) bool { return f.Peers[i].Machine < f.Peers[j].Machine })
	return f
}
