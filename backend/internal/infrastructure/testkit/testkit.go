// Package testkit holds the helpers tests in many packages need, so each
// has one copy: waiting until something holds (Eventually), a clock a test
// steps (Clock), and the standard logger captured for one test
// (CaptureLog). Only tests import it; it uses the standard library only.
package testkit

import (
	"bytes"
	"log"
	"sync"
	"testing"
	"time"
)

// Every is how often Eventually asks.
const Every = 10 * time.Millisecond

// Eventually asks ok every few milliseconds until it holds, and fails the
// test when it still doesn't after within. It returns as soon as ok holds,
// so a generous within costs nothing on a fast machine: use it in place of
// a sleep followed by a check.
func Eventually(t testing.TB, what string, within time.Duration, ok func() bool) {
	t.Helper()
	end := time.Now().Add(within)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("not within %s: %s", within, what)
		}
		time.Sleep(Every)
	}
}

// Clock is a clock a test sets and steps; safe for concurrent use (the code
// under test may read it from its own goroutines).
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock is a clock at t.
func NewClock(t time.Time) *Clock { return &Clock{t: t} }

// Now is the clock's time; pass c.Now where code takes a func() time.Time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Add moves the clock on by d.
func (c *Clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// Set puts the clock at t.
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// CaptureLog sends the standard logger to a buffer, without its date and
// time, until the test ends (then it is put back as it was). The func it
// returns is what was logged so far. Writes are locked, so code under test
// may log from its own goroutines.
//
// Not for parallel tests: the standard logger is one for the whole binary,
// so two tests capturing it at once would take each other's lines. It
// calls t.Setenv, which makes such a test fail (panic) at once, on either
// side of t.Parallel.
func CaptureLog(t testing.TB) func() string {
	t.Helper()
	t.Setenv("AGENTSDECK_TESTKIT_LOG", "captured") // refuses a parallel test
	b := &lockedBuffer{}
	out, flags := log.Writer(), log.Flags()
	log.SetOutput(b)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(out); log.SetFlags(flags) })
	return b.String
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
