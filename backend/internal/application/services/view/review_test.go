package view

// Tests from the security review of "view another machine" (PRs #406 to
// #411). Each was a proof of a weakness (VA-01, VA-02, VA-04, VA-05) and
// now holds the fix; the ones named "Holds" are attacks that failed then
// and must go on failing.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// wrongProof is a proof of the right size that isn't one: it costs the
// caller nothing (no slow hash), and the target counts it as a wrong
// password.
var wrongProof = make([]byte, 32)

// guess sends one wrong proof as from and says what came back.
func (d *deck) guess(t *testing.T, from Viewer) error {
	t.Helper()
	c, err := d.Start(garage, from, nonce(7))
	if err != nil {
		return err
	}
	_, err = d.Open(from, c.ID, wrongProof, "web")
	return err
}

func named(i int) Viewer {
	return Viewer{Name: fmt.Sprintf("m%02d", i), CA: "cc:33", Serial: fmt.Sprint(2000 + i)}
}

// VA-01. The lock was per viewing machine and nothing counted across
// machines. A member with admin scope may introduce any number of new
// machines, and each new name started with a full budget: 60 names made
// 300 wrong guesses at one instant. Now the wrong passwords of all
// machines together are counted too, and viewpass.TotalTries within
// viewpass.TotalWindow lock viewing for every machine.
func TestWrongPasswordsAreCountedAcrossMachines(t *testing.T) {
	d := withPassword(t)
	wrong, refused := 0, 0
	for i := 0; i < 60; i++ {
		for n := 0; n < viewpass.MaxTries; n++ {
			err := d.guess(t, named(i))
			var w *WrongError
			var l *LockedError
			switch {
			case errors.As(err, &w):
				wrong++
			case errors.As(err, &l) && wrong < viewpass.TotalTries:
				wrong++ // the guess that locked was looked at too
				if !l.All && wrong%viewpass.MaxTries != 0 {
					t.Fatalf("%s, guess %d: locked alone after %d wrong", named(i).Name, n+1, wrong)
				}
			case errors.As(err, &l):
				refused++
				if !l.All || !l.Until.Equal(d.clock.now().Add(viewpass.FirstTotalLock)) {
					t.Fatalf("%s, guess %d: %+v", named(i).Name, n+1, l)
				}
			default:
				t.Fatalf("%s, guess %d: %v", named(i).Name, n+1, err)
			}
		}
	}
	if wrong != viewpass.TotalTries || refused != 300-viewpass.TotalTries {
		t.Fatalf("%d wrong passwords were looked at and %d refused, want %d and %d", wrong, refused, viewpass.TotalTries, 300-viewpass.TotalTries)
	}
	// It is in the audit log, once, with until when.
	var locks []string
	for _, l := range d.audit.take() {
		if l.Action == "view-lock-all" {
			locks = append(locks, l.Detail)
			if l.Status != 429 || !strings.Contains(l.Detail, "viewing is locked for every machine until") {
				t.Errorf("audit: %+v", l)
			}
		}
	}
	if len(locks) != 1 {
		t.Fatalf("view-lock-all lines: %v", locks)
	}
	// The owner sees it, and no machine opens a view: not a new name, not
	// the owner's own machine with the right password.
	until := d.clock.now().Add(viewpass.FirstTotalLock)
	if g := d.Guard(); !g.LockedUntil.Equal(until) {
		t.Fatalf("guard: %+v", g)
	}
	var l *LockedError
	if _, err := d.try(t, studio, password); !errors.As(err, &l) || !l.All {
		t.Fatalf("the right password while viewing is locked: %v", err)
	}
	// A restart keeps it: a new service on the same store.
	again := NewService(d.store, d.audit, d.clock.now)
	if _, err := again.Start(garage, named(99), nonce(1)); !errors.As(err, &l) || !l.All {
		t.Fatalf("after a restart: %v", err)
	}
	// A new password doesn't lift it, and neither does a reset.
	if err := d.ChangePassword("local", password, "another long password"); err != nil {
		t.Fatal(err)
	}
	if err := d.ResetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	if _, err := d.try(t, studio, password); !errors.As(err, &l) || !l.All {
		t.Fatalf("after a new password: %v", err)
	}
	// When it is over the owner views again, and the next lock for
	// everyone is twice as long.
	d.clock.add(viewpass.FirstTotalLock)
	if _, err := d.try(t, studio, password); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
	if g := d.Guard(); !g.LockedUntil.IsZero() || g.Wrong != 0 {
		t.Fatalf("guard after the lock: %+v", g)
	}
	var last error
	for i := 100; i < 100+viewpass.TotalTries/(viewpass.MaxTries-1); i++ {
		for n := 0; n < viewpass.MaxTries-1; n++ { // four each: no machine locks itself
			last = d.guess(t, named(i))
		}
	}
	if !errors.As(last, &l) || !l.All || !l.Until.Equal(d.clock.now().Add(2*viewpass.FirstTotalLock)) {
		t.Fatalf("the second lock for every machine: %v", last)
	}
}

// One machine alone never locks the others out: its own locks keep it
// under the count.
func TestOneMachineAloneLocksOnlyItself(t *testing.T) {
	d := withPassword(t)
	start := d.clock.now()
	for d.clock.now().Sub(start) < 72*time.Hour {
		err := d.guess(t, studio)
		var l *LockedError
		if errors.As(err, &l) {
			if l.All {
				t.Fatalf("one machine's guesses locked every machine, %v in", d.clock.now().Sub(start))
			}
			d.clock.add(l.Until.Sub(d.clock.now()))
		}
	}
	attic := Viewer{Name: "attic", CA: "cc:33", Serial: "3003"}
	if _, err := d.try(t, attic, password); err != nil {
		t.Fatalf("another machine after three days of studio guessing: %v", err)
	}
}

// VA-02. A right password used to forget the wrong ones: someone holding
// studio's certificate guessed four times between the owner's own views,
// for ever, and never locked. Now a right password takes nothing back.
func TestARightPasswordKeepsTheWrongOnes(t *testing.T) {
	d := withPassword(t)
	for n := 0; n < viewpass.MaxTries-1; n++ {
		var w *WrongError
		if err := d.guess(t, studio); !errors.As(err, &w) {
			t.Fatalf("guess %d: %v", n+1, err)
		}
	}
	if _, err := d.try(t, studio, password); err != nil { // the owner's own view
		t.Fatalf("the owner's view: %v", err)
	}
	if a := d.store.tries["studio"]; a.Wrong != viewpass.MaxTries-1 {
		t.Fatalf("after the right password: %+v", a)
	}
	d.audit.take()
	var l *LockedError
	if err := d.guess(t, studio); !errors.As(err, &l) || l.All {
		t.Fatalf("the fifth wrong password, after a right one: %v", err)
	}
	locked := false
	for _, line := range d.audit.take() {
		locked = locked || line.Action == "view-lock"
	}
	if !locked || len(d.Locks()) != 1 {
		t.Fatal("no view-lock line, or no lock")
	}
	// And the ladder stays too: after the lock and a right password, the
	// next lock is twice as long.
	d.clock.add(viewpass.FirstLock)
	if _, err := d.try(t, studio, password); err != nil {
		t.Fatal(err)
	}
	var err error
	for n := 0; n < viewpass.MaxTries; n++ {
		err = d.guess(t, studio)
	}
	if !errors.As(err, &l) || !l.Until.Equal(d.clock.now().Add(2*viewpass.FirstLock)) {
		t.Fatalf("the second lock: %v", err)
	}
}

// VA-04, the service's half. While the kept count can't be read, every
// machine is locked out, nothing is saved over the file, and the next call
// reads again: when it reads, the locks in it are as they were.
func TestAnUnreadableCountLocksEveryMachine(t *testing.T) {
	d := withPassword(t)
	until := d.clock.now().Add(viewpass.MaxLock)
	d.store.tries = map[string]viewpass.Attempts{"studio": {Locks: 7, LockedUntil: until, Last: d.clock.now()}}
	d.store.noTries = errors.New("view-attempts.json can't be read (too many open files)")
	d.store.saves = 0
	d.restart()
	attic := Viewer{Name: "attic", CA: "cc:33", Serial: "3003"}
	for _, from := range []Viewer{studio, attic} {
		var l *LockedError
		if _, err := d.try(t, from, password); !errors.As(err, &l) || !l.All {
			t.Fatalf("%s while the count can't be read: %v", from.Name, err)
		}
	}
	if g := d.Guard(); g.Unreadable == "" || len(d.Locks()) != 0 {
		t.Fatalf("guard: %+v", g)
	}
	if d.store.saves != 0 {
		t.Fatal("the count was saved over while it couldn't be read")
	}
	if l := d.audit.take(); len(l) != 1 || l[0].Status != 429 || !strings.Contains(l[0].Detail, "can't be read") {
		t.Fatalf("audit: %+v", l)
	}
	// It reads again: attic views, and studio's lock is still there.
	d.store.mu.Lock()
	d.store.noTries = nil
	d.store.mu.Unlock()
	if _, err := d.try(t, attic, password); err != nil {
		t.Fatalf("attic once the count reads: %v", err)
	}
	var l *LockedError
	if _, err := d.try(t, studio, password); !errors.As(err, &l) || l.All || !l.Until.Equal(until) {
		t.Fatalf("studio once the count reads: %v", err)
	}
	if g := d.Guard(); g.Unreadable != "" {
		t.Fatalf("guard once it reads: %+v", g)
	}
}

// asleep is t as the clock reads it after the computer slept for d: the
// wall clock moved on, the monotonic reading did not (Go's monotonic clock
// stops during sleep on macOS and Linux, golang/go#24595). time.Time is
// {wall uint64; ext int64; loc}: with a monotonic reading, ext is that
// reading in nanoseconds.
func asleep(t time.Time, d time.Duration) time.Time {
	later := t.Add(d) // wall and monotonic both moved
	type raw struct {
		wall uint64
		ext  int64
		loc  *time.Location
	}
	(*raw)(unsafe.Pointer(&later)).ext -= int64(d) // the monotonic reading stayed
	return later
}

// VA-05. The service ran on time.Now and compared the times in memory, so
// Go used their monotonic readings, which stop while the computer sleeps:
// a view 3 hours old by the wall clock still read. Now the service reads
// the wall clock only, whatever clock it is given.
func TestAViewEndsOverSleep(t *testing.T) {
	start := time.Now() // with a monotonic reading, as in the running service
	var mu sync.Mutex
	now := start
	store, audit := &fakeStore{}, &fakeAudit{}
	svc := NewService(store, audit, func() time.Time { mu.Lock(); defer mu.Unlock(); return now })
	d := &deck{Service: svc, store: store, audit: audit}
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	sleep := func(span time.Duration) {
		mu.Lock()
		now = asleep(now, span)
		mu.Unlock()
	}
	o, err := d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	sleep(3 * time.Hour)
	if now.Sub(start) > time.Minute {
		t.Skip("this Go compares the wall clock already")
	}
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedRanOut {
		t.Fatalf("a view opened before a 3 hour sleep: %q", why)
	}
	if len(d.Sessions()) != 0 {
		t.Error("the view is still listed")
	}
	// Idle time too.
	o, err = d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	sleep(viewpass.IdleTime)
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedIdle {
		t.Fatalf("a view idle over a sleep: %q", why)
	}
	// And a lock ends when it says, not a sleep later.
	var l *LockedError
	for n := 0; n < viewpass.MaxTries; n++ {
		err = d.guess(t, studio)
	}
	if !errors.As(err, &l) {
		t.Fatalf("not locked: %v", err)
	}
	sleep(viewpass.FirstLock)
	if _, err := d.try(t, studio, password); err != nil {
		t.Fatalf("after sleeping the lock out: %v", err)
	}
}

// No finding: 5 wrong proofs lock, however many arrive at once. Three
// checks may be open, every Open runs under one lock, and a locked machine
// is refused before its proof is looked at.
func TestRaceOnAttemptsHolds(t *testing.T) {
	d := withPassword(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	wrong := 0
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var w *WrongError
			if err := d.guess(t, studio); errors.As(err, &w) {
				mu.Lock()
				wrong++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wrong > viewpass.MaxTries-1 {
		t.Fatalf("%d wrong passwords were answered 401 before the lock", wrong)
	}
	kept, _ := d.store.Attempts()
	if a := kept.Machines["studio"]; a.Locks != 1 || a.Wrong != 0 {
		t.Fatalf("after 200 parallel guesses: %+v", a)
	}
	if n := kept.All.Count(d.clock.now()); n != viewpass.MaxTries {
		t.Fatalf("%d wrong passwords counted across machines, want %d", n, viewpass.MaxTries)
	}
}

// No finding: a check and a view are for one certificate. The same machine
// name with another serial (it joined again) opens nothing with the old
// check and reads nothing with the old token.
func TestCertSerialChangeHolds(t *testing.T) {
	d := withPassword(t)
	again := Viewer{Name: studio.Name, CA: studio.CA, Serial: "1002"}
	c, err := d.Start(garage, studio, nonce(5))
	if err != nil {
		t.Fatal(err)
	}
	proof, _, _ := viewpass.Proof(password, viewpass.Exchange{Viewer: studio.Name, ViewerCA: studio.CA, Target: garage.Name, TargetCA: garage.CA,
		ViewerNonce: nonce(5), TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter})
	if _, err := d.Open(again, c.ID, proof, "web"); err != ErrChallenge {
		t.Fatalf("a check opened with another certificate: %v", err)
	}
	o, err := d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	var e *EndedError
	if err := d.Check(again, o.Token); !errors.As(err, &e) {
		t.Fatalf("a token used with another certificate: %v", err)
	}
	// Another CA under the same name and serial: no.
	if err := d.Check(Viewer{Name: studio.Name, CA: "ee:55", Serial: studio.Serial}, o.Token); !errors.As(err, &e) {
		t.Fatalf("a token used under another CA: %v", err)
	}
	// A closed token is good for nothing, and a second view ends the first.
	o2, err := d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Check(studio, o.Token); !errors.As(err, &e) {
		t.Fatalf("the first token after a second view: %v", err)
	}
	d.Close(studio, o2.Token)
	if err := d.Check(studio, o2.Token); !errors.As(err, &e) {
		t.Fatalf("a token after close: %v", err)
	}
}

// No finding: a proof made for garage opens nothing on attic, even when
// attic has the same password and the machine in the middle (garage)
// passes attic's own nonce and salt on to studio: the names and CA
// fingerprints differ.
func TestRelayToAThirdMachineHolds(t *testing.T) {
	attic := withPassword(t) // the third machine, same password
	atticSelf := Self{Name: "attic", CA: "dd:44"}
	garageAsViewer := Viewer{Name: "garage", CA: garage.CA, Serial: "7001"}
	// garage starts a check on attic and hands attic's challenge to studio
	// as if it were its own.
	c, err := attic.Start(atticSelf, garageAsViewer, nonce(5))
	if err != nil {
		t.Fatal(err)
	}
	// studio makes its proof for garage, as it always does, from what it pinned.
	proof, _, err := viewpass.Proof(password, viewpass.Exchange{Viewer: studio.Name, ViewerCA: studio.CA, Target: garage.Name, TargetCA: garage.CA,
		ViewerNonce: nonce(5), TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter})
	if err != nil {
		t.Fatal(err)
	}
	// garage relays it to attic.
	var w *WrongError
	if _, err := attic.Open(garageAsViewer, c.ID, proof, "web"); !errors.As(err, &w) {
		t.Fatalf("a relayed proof on a third machine: %v", err)
	}
}

// R-1 of the recheck, over the link's service: 19 wrong passwords an hour
// under new names never locked. The 50th within a day does now, for every
// machine, and Guard says how the day stands before that.
func TestJustUnderTheHourlyCountLocksWithinADay(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	wrong, name := 0, 0
	lockedAll := false
	for hour := 0; hour < 24 && !lockedAll; hour++ {
		for i := 0; i < viewpass.TotalTries-1 && !lockedAll; i++ {
			if i%4 == 0 {
				name++ // four a name: no name is ever locked out
			}
			v := Viewer{Name: fmt.Sprintf("new-%d", name), CA: "cc", Serial: fmt.Sprint(name)}
			_ = d.guess(t, v)
			wrong++
			if g := d.Guard(); !g.LockedUntil.IsZero() {
				lockedAll = true
			} else if g.WrongDay != wrong {
				t.Fatalf("the day's count: %d after %d wrong", g.WrongDay, wrong)
			}
		}
		d.clock.add(time.Hour)
	}
	if l := d.audit.take(); len(l) == 0 || l[len(l)-1].Action != "view-lock-all" || !strings.Contains(l[len(l)-1].Detail, "50 wrong passwords within 24h0m0s") {
		t.Errorf("the audit line of the day's lock: %+v", l[max(len(l)-1, 0):])
	}
	if !lockedAll || wrong != viewpass.DayTries {
		t.Fatalf("%d wrong passwords at %d an hour: locked for all %v, want a lock at %d", wrong, viewpass.TotalTries-1, lockedAll, viewpass.DayTries)
	}
}
