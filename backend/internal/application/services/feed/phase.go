package feed

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strconv"
)

// ErrInResetHook: a reset hook called what Reset holds until its hooks
// return (it would wait for itself for ever). An OnBeforeReset hook may
// read but not write; an OnReset hook may write but not read; neither may
// call Reset.
var ErrInResetHook = errors.New("feed: called from a reset hook")

// resetPhase is where a Reset is: its hooks run in the goroutine that
// called it, and what they may call depends on the phase.
type resetPhase int

const (
	notResetting resetPhase = iota
	beforeReset             // OnBeforeReset hooks run; writes wait
	afterReset              // the feed is empty; OnReset hooks run; readers wait
)

// setPhase records the phase of the Reset running in this goroutine.
func (s *Service) setPhase(p resetPhase) {
	s.phaseMu.Lock()
	s.phase = p
	s.resetter = 0
	if p != notResetting {
		s.resetter = goroutine()
	}
	s.phaseMu.Unlock()
}

// resetting is the phase of a running Reset, and whether this goroutine
// is the one running it (its hooks run here).
func (s *Service) resetting() (resetPhase, bool) {
	s.phaseMu.Lock()
	p, g := s.phase, s.resetter
	s.phaseMu.Unlock()
	if p == notResetting {
		return p, false
	}
	return p, g == goroutine()
}

// inHook refuses a call that a hook of phase p can't make: what Reset
// holds there. Other goroutines just wait for Reset as usual.
func (s *Service) inHook(p resetPhase, what string) error {
	if now, mine := s.resetting(); mine && (now == p || p == notResetting) {
		return fmt.Errorf("%w: %s", ErrInResetHook, what)
	}
	return nil
}

const (
	readInOnReset = "an OnReset hook can't read the feed: Reset keeps readers out until its hooks return"
	writeInBefore = "an OnBeforeReset hook can't change the feed: Reset keeps writes out until its hooks return"
	resetInReset  = "a reset hook can't call Reset"
)

// goroutine is the id of the calling goroutine, read from its stack
// header ("goroutine 42 [running]:"). Only asked while a Reset runs.
func goroutine() uint64 {
	var buf [64]byte
	b := buf[:runtime.Stack(buf[:], false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	if i := bytes.IndexByte(b, ' '); i > 0 {
		b = b[:i]
	}
	n, _ := strconv.ParseUint(string(b), 10, 64)
	return n
}
