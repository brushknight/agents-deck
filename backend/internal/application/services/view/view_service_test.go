package view

import (
	"bytes"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

const password = "correct horse battery"

type deck struct {
	*Service
	store *fakeStore
	audit *fakeAudit
	clock *fakeClock
}

// restart forgets the counts the service holds in memory, as a restart
// would: the next call reads what the store has.
func (d *deck) restart() {
	d.mu.Lock()
	d.tries = nil
	d.mu.Unlock()
}

func newDeck(t *testing.T) *deck {
	t.Helper()
	d := &deck{store: &fakeStore{}, audit: &fakeAudit{}, clock: &fakeClock{t: time.Unix(1_700_000_000, 0)}}
	d.Service = NewService(d.store, d.audit, d.clock.now)
	return d
}

func TestNoPasswordMeansViewingIsOff(t *testing.T) {
	d := newDeck(t)
	if st := d.Status(); st.Set || !st.Since.IsZero() {
		t.Fatalf("a new machine: %+v", st)
	}
	d.store.broken = true
	if st := d.Status(); st.Set {
		t.Fatal("a verifier that can't be read counts as set")
	}
}

// A verifier that can't be read is logged once, not at every hello, and
// once more when it reads again.
func TestAnUnreadableVerifierIsLoggedOnce(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	d.store.mu.Lock()
	d.store.broken = true
	d.store.mu.Unlock()
	for range 20 {
		if d.Status().Set {
			t.Fatal("set while the file can't be read")
		}
	}
	if n := strings.Count(buf.String(), "viewing is off"); n != 1 {
		t.Fatalf("logged %d times:\n%s", n, buf.String())
	}
	d.store.mu.Lock()
	d.store.broken = false
	d.store.mu.Unlock()
	if st := d.Status(); !st.Set {
		t.Fatal("the password is gone after the file reads again")
	}
	d.Status()
	if n := strings.Count(buf.String(), "reads again"); n != 1 {
		t.Fatalf("logged the recovery %d times:\n%s", n, buf.String())
	}
}

func TestSetAndClearPassword(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", "short"); err != viewpass.ErrTooShort {
		t.Fatalf("a short password: %v", err)
	}
	if d.Status().Set || len(d.audit.take()) != 0 {
		t.Fatal("a refused password changed something")
	}
	d.store.tries = map[string]viewpass.Attempts{"studio": {Wrong: 3}}
	d.restart()
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	st := d.Status()
	if !st.Set || !st.Since.Equal(d.clock.now()) {
		t.Fatalf("after set: %+v", st)
	}
	if d.store.tries["studio"].Wrong != 3 {
		t.Error("a new password took a machine's wrong tries back")
	}
	lines := d.audit.take()
	if len(lines) != 1 || lines[0].Device != "local" || lines[0].Action != "view-password set" || lines[0].Status != 200 {
		t.Fatalf("audit: %+v", lines)
	}
	if strings.Contains(lines[0].Detail+lines[0].Action, password) {
		t.Error("the password is in the audit log")
	}
	// Changing it makes another salt and another verifier.
	first := *d.store.v
	d.clock.add(time.Hour)
	if err := d.ChangePassword("web", password, password); err != nil {
		t.Fatal(err)
	}
	if string(first.Salt) == string(d.store.v.Salt) || string(first.StoredKey) == string(d.store.v.StoredKey) {
		t.Error("the same password twice gave the same verifier")
	}
	d.audit.take()
	if err := d.ClearPassword("web", password); err != nil {
		t.Fatal(err)
	}
	if d.Status().Set {
		t.Fatal("set after clear")
	}
	if l := d.audit.take(); len(l) != 1 || l[0].Action != "view-password clear" || l[0].Device != "web" {
		t.Fatalf("audit: %+v", l)
	}
	if err := d.ClearPassword("web", ""); err != nil || len(d.audit.take()) != 1 {
		t.Errorf("clearing with none set: %v", err)
	}
}

// VA-11 of the security review. The password used to be replaced on the
// unix socket with no question asked, so any program on the machine, and
// any agent a member prompts from its own machine, could put its own in.
// Now a set password is changed or cleared only with that password.
func TestAChangeNeedsTheCurrentPassword(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	kept := *d.store.v
	d.audit.take()
	const other = "chosen on another machine"
	for name, try := range map[string]func() error{
		"set again":                 func() error { return d.SetPassword("local", other) },
		"change without it":         func() error { return d.ChangePassword("local", "", other) },
		"change with a wrong one":   func() error { return d.ChangePassword("local", "not the password!", other) },
		"change with the new one":   func() error { return d.ChangePassword("local", other, other) },
		"clear without it":          func() error { return d.ClearPassword("local", "") },
		"clear with a wrong one":    func() error { return d.ClearPassword("local", "not the password!") },
		"clear with a short one":    func() error { return d.ClearPassword("local", "short") },
		"change with one too short": func() error { return d.ChangePassword("local", "short", other) },
	} {
		if err := try(); !errors.Is(err, ErrCurrent) {
			t.Errorf("%s: %v, want ErrCurrent", name, err)
		}
		l := d.audit.take()
		if len(l) != 1 || l[0].Status != 403 || !strings.Contains(l[0].Detail, "not the current password") {
			t.Errorf("%s: audit %+v", name, l)
		}
		if string(d.store.v.StoredKey) != string(kept.StoredKey) {
			t.Fatalf("%s: the password changed", name)
		}
	}
	// A new password that breaks the rule is refused before anything is asked.
	if err := d.ChangePassword("local", password, "short"); err != viewpass.ErrTooShort {
		t.Errorf("a short new password: %v", err)
	}
	// With it, both work.
	if err := d.ChangePassword("local", password, other); err != nil {
		t.Fatal(err)
	}
	if !d.store.v.Matches(other) || d.store.v.Matches(password) {
		t.Fatal("the change kept the old password")
	}
	if err := d.ClearPassword("local", other); err != nil || d.Status().Set {
		t.Fatalf("clear with the current password: %v", err)
	}
	// A kept password that can't be read can't be checked against: no
	// change and no clear, only a reset.
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	d.store.broken = true
	if err := d.ChangePassword("local", password, other); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a change over an unreadable file: %v", err)
	}
	if err := d.SetPassword("local", other); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a set over an unreadable file: %v", err)
	}
	if err := d.ClearPassword("local", password); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a clear of an unreadable file: %v", err)
	}
	if err := d.ResetPassword("local", other); err != nil || !d.Status().Set {
		t.Errorf("a reset over an unreadable file: %v", err)
	}
}

// The way out for a forgotten password asks nothing, so it is loud: its
// own audit line, and Status says so for a day. It lifts no lock.
func TestAResetIsLoudAndLiftsNoLock(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	first := d.clock.now()
	if st := d.Status(); !st.Reset.IsZero() || st.ResetBy != "" || !st.First.Equal(first) || st.FirstBy != "local" {
		t.Fatalf("a first password: no reset, and the owner is told viewing was turned on: %+v", st)
	}
	if l := d.audit.take(); len(l) != 1 || l[0].Action != "view-password set" || !strings.Contains(l[0].Detail, "the first password") {
		t.Fatalf("audit: %+v", l)
	}
	until := d.clock.now().Add(viewpass.MaxLock)
	d.store.tries = map[string]viewpass.Attempts{"studio": {Locks: 7, LockedUntil: until}}
	d.store.all = viewpass.Budget{Locks: 2, LockedUntil: until}
	d.restart()
	d.audit.take()
	d.clock.add(time.Minute)
	const other = "set without the old one"
	if err := d.ResetPassword("local", "short"); err != viewpass.ErrTooShort {
		t.Fatalf("a short password: %v", err)
	}
	if err := d.ResetPassword("local", other); err != nil {
		t.Fatal(err)
	}
	if !d.store.v.Matches(other) {
		t.Fatal("the reset didn't set the password")
	}
	l := d.audit.take()
	if len(l) != 1 || l[0].Action != "view-password reset" || l[0].Device != "local" || l[0].Status != 200 ||
		!strings.Contains(l[0].Detail, "without the current password") || strings.Contains(l[0].Detail+l[0].Action, other) {
		t.Fatalf("audit: %+v", l)
	}
	if d.store.tries["studio"].Locks != 7 || !d.store.tries["studio"].LockedUntil.Equal(until) ||
		!d.store.all.LockedUntil.Equal(until) || d.store.all.Locks != 2 {
		t.Errorf("the reset touched the locks: %+v %+v", d.store.tries, d.store.all)
	}
	at := d.clock.now()
	if st := d.Status(); !st.Set || !st.Reset.Equal(at) || st.ResetBy != "local" {
		t.Fatalf("after the reset: %+v", st)
	}
	// A change with the new password right after doesn't hide the reset.
	d.clock.add(time.Hour)
	if err := d.ChangePassword("web", other, password); err != nil {
		t.Fatal(err)
	}
	if st := d.Status(); !st.Reset.Equal(at) || st.ResetBy != "local" {
		t.Errorf("a change hid the reset: %+v", st)
	}
	d.clock.add(viewpass.ResetWarning - time.Hour - time.Second)
	if st := d.Status(); st.Reset.IsZero() {
		t.Error("the warning went before its time")
	}
	d.clock.add(time.Second)
	if st := d.Status(); !st.Reset.IsZero() || st.ResetBy != "" || !st.Set {
		t.Errorf("a day later: %+v", st)
	}
	// A change with the current password is no reset and no first one.
	if err := d.ChangePassword("web", password, other); err != nil {
		t.Fatal(err)
	}
	if st := d.Status(); !st.Reset.IsZero() || !st.First.IsZero() {
		t.Errorf("a change with the current password is marked: %+v", st)
	}
}

// R-3 of the recheck. The reset's mark was kept in the verifier, so a
// clear and a new first password (both possible for whoever did the
// reset) took it away, and the owner was told nothing. It is kept with the
// counts now, where only time reaches it.
func TestClearAndSetDontHideAReset(t *testing.T) {
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	d.clock.add(2 * viewpass.ResetWarning)
	const chosen = "chosen by someone else"
	if err := d.ResetPassword("local", chosen); err != nil {
		t.Fatal(err)
	}
	at := d.clock.now()
	d.clock.add(time.Minute)
	if err := d.ClearPassword("local", chosen); err != nil {
		t.Fatal(err)
	}
	// Said also while no password is set.
	if st := d.Status(); st.Set || !st.Reset.Equal(at) || st.ResetBy != "local" {
		t.Fatalf("after the clear: %+v", st)
	}
	d.clock.add(time.Minute)
	if err := d.SetPassword("local", chosen); err != nil {
		t.Fatal(err)
	}
	st := d.Status()
	if !st.Set || !st.Reset.Equal(at) || st.ResetBy != "local" {
		t.Fatalf("reset, clear, set hid the reset: %+v", st)
	}
	if !st.First.Equal(d.clock.now()) || st.FirstBy != "local" {
		t.Fatalf("the new first password isn't said: %+v", st)
	}
	d.clock.add(viewpass.ResetWarning)
	if st := d.Status(); !st.Reset.IsZero() || !st.First.IsZero() || !st.Set {
		t.Fatalf("a day later: %+v", st)
	}
}

// A machine starts with no view password, and the first one asks for
// nothing: one call turned viewing on with someone else's password, and
// nothing told the owner. Now it is said for a day, like a reset.
func TestTheFirstPasswordIsSaid(t *testing.T) {
	d := newDeck(t)
	if st := d.Status(); st.Set || !st.First.IsZero() || !st.Reset.IsZero() {
		t.Fatalf("a new machine: %+v", st)
	}
	if err := d.SetPassword("web", password); err != nil {
		t.Fatal(err)
	}
	at := d.clock.now()
	if st := d.Status(); !st.First.Equal(at) || st.FirstBy != "web" || !st.Reset.IsZero() {
		t.Fatalf("after the first password: %+v", st)
	}
	// After the password file was removed by hand too: the next password
	// is a first one again.
	d.clock.add(2 * viewpass.ResetWarning)
	d.store.v = nil
	if err := d.SetPassword("local", "set after the file went"); err != nil {
		t.Fatal(err)
	}
	if st := d.Status(); !st.First.Equal(d.clock.now()) || st.FirstBy != "local" {
		t.Fatalf("a password after the file was removed: %+v", st)
	}
	// The counts can't be read: the password is still set, nothing is
	// written over the counts, and the owner hears about that instead.
	d2 := newDeck(t)
	d2.store.noTries = errors.New("view-attempts.json: not JSON")
	if err := d2.SetPassword("local", password); err != nil || d2.store.saves != 0 {
		t.Fatalf("with counts that can't be read: %v, %d saves", err, d2.store.saves)
	}
}

func TestSetPasswordThatCantBeSavedChangesNothing(t *testing.T) {
	d := newDeck(t)
	d.store.failSave = true
	if err := d.SetPassword("local", password); err == nil {
		t.Fatal("no error")
	}
	if d.Status().Set || len(d.audit.take()) != 0 {
		t.Fatal("a failed save left a password or an audit line")
	}
}
