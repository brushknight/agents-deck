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
	"errors"
	"log"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
)

// HLC is this machine's hybrid logical clock, reading the manager's wall
// clock (SetClock steps it in tests). Made on first use.
func (m *Manager) HLC() *clock.HLC {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if m.hlc == nil {
		m.hlc = clock.New(m.Name, m.clock)
	}
	return m.hlc
}

// hello is what this machine says in GET /node/v1/hello: its name, version,
// CA, a fresh reading of its clocks and where it listens (addresses.go).
func (m *Manager) hello() Hello {
	h := Hello{Name: m.Name, Version: m.Version, Fingerprint: m.CA.Fingerprint(),
		Clock: m.HLC().Now(), Wall: m.clock().UnixMilli()}
	if m.Announce != nil {
		h.Addresses = cleanAddresses(m.Announce())
	}
	return h
}

// noteClock takes in the clocks a machine sent in its hello (h), answered
// between sent and received by this machine's wall clock, and logs once
// when the skew goes over clock.WarnSkew and once when it is back under.
func (m *Manager) noteClock(name string, h Hello, sent, received time.Time, rtt time.Duration) {
	if h.Clock.IsZero() || h.Wall == 0 { // a machine from before clocks
		m.lmu.Lock()
		p := m.peer(name)
		p.skewKnown, p.skewed = false, false
		m.lmu.Unlock()
		return
	}
	// A clock more than clock.MaxAhead ahead is not taken in (it would drag
	// this machine's clock along for good); the skew warning says why.
	if _, err := m.HLC().Observe(h.Clock); err != nil && !errors.Is(err, clock.ErrTooFarAhead) {
		log.Printf("node: %s's clock: %v", name, err)
	}
	skew := clock.Skew(sent, received, time.UnixMilli(h.Wall))
	skewed := clock.Skewed(skew, rtt)
	m.lmu.Lock()
	p := m.peer(name)
	was := p.skewed
	p.skew, p.skewKnown, p.skewed = skew, true, skewed
	m.lmu.Unlock()
	switch {
	case skewed && !was:
		log.Printf("node: %s's clock is %s (warned over %s): turn on automatic date and time on both machines",
			name, clock.Words(skew), clock.WarnSkew)
	case !skewed && was:
		log.Printf("node: %s's clock agrees with this machine's again", name)
	}
}

// ClockSkews is, for each machine whose hello carried a clock, how far its
// wall clock is from this one's, by name (GET /admin/v1/system, agentctl
// doctor).
func (m *Manager) ClockSkews() []deckfacts.PeerClock {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	var out []deckfacts.PeerClock
	for name, p := range m.peers {
		if p.skewKnown {
			out = append(out, deckfacts.PeerClock{Machine: name, Skew: p.skew, RTT: p.rtt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Machine < out[j].Machine })
	return out
}
