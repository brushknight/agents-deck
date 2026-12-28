package view

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

var (
	garage = Self{Name: "garage", CA: "aa:11"}
	studio = Viewer{Name: "studio", CA: "bb:22", Serial: "1001"}
)

func nonce(b byte) []byte { return bytes.Repeat([]byte{b}, viewpass.NonceBytes) }

// try is the viewing machine's side of one check with pw: start, make the
// proof, open.
func (d *deck) try(t *testing.T, from Viewer, pw string) (Opened, error) {
	t.Helper()
	c, err := d.Start(garage, from, nonce(5))
	if err != nil {
		return Opened{}, err
	}
	proof, expect, err := viewpass.Proof(pw, viewpass.Exchange{Viewer: from.Name, ViewerCA: from.CA, Target: garage.Name, TargetCA: garage.CA,
		ViewerNonce: nonce(5), TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter})
	if err != nil {
		t.Fatal(err)
	}
	o, err := d.Open(from, c.ID, proof, "web")
	if err == nil && !viewpass.Signed(expect, o.Signature) {
		t.Fatal("the target's signature doesn't check")
	}
	return o, err
}

func withPassword(t *testing.T) *deck {
	t.Helper()
	d := newDeck(t)
	if err := d.SetPassword("local", password); err != nil {
		t.Fatal(err)
	}
	d.audit.take()
	return d
}

func ended(err error) string {
	var e *EndedError
	if !errors.As(err, &e) {
		return fmt.Sprintf("not ended: %v", err)
	}
	return e.Why
}

func TestNoPasswordNoView(t *testing.T) {
	d := newDeck(t)
	if _, err := d.Start(garage, studio, nonce(1)); err != ErrOff {
		t.Fatalf("start without a password: %v", err)
	}
	if len(d.store.tries) != 0 {
		t.Error("a start with viewing off was counted")
	}
	d.store.broken = true
	if _, err := d.Start(garage, studio, nonce(1)); err != ErrOff {
		t.Fatalf("start with a verifier that can't be read: %v", err)
	}
}

func TestRightPasswordOpensAView(t *testing.T) {
	d := withPassword(t)
	o, err := d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	if o.Idle != viewpass.IdleTime || !o.Expires.Equal(d.clock.now().Add(viewpass.MaxLife)) || o.Token == "" {
		t.Fatalf("opened: %+v", o)
	}
	if err := d.Check(studio, o.Token); err != nil {
		t.Fatalf("the view just opened: %v", err)
	}
	ss := d.Sessions()
	if len(ss) != 1 || ss[0].Viewer != "studio" || ss[0].By != "web@studio" {
		t.Fatalf("sessions: %+v", ss)
	}
	lines := d.audit.take()
	if len(lines) != 1 || lines[0].Action != "view-open" || lines[0].Status != 200 || lines[0].Device != "studio" ||
		lines[0].Detail != "asked by web@studio" {
		t.Fatalf("audit: %+v", lines)
	}
	// The token is this machine's and this certificate's only.
	if why := ended(d.Check(Viewer{Name: "attic", CA: "cc", Serial: "7"}, o.Token)); why != "" {
		t.Errorf("another machine with the token: %q", why)
	}
	other := studio
	other.Serial = "2002"
	if err := d.Check(other, o.Token); err == nil {
		t.Error("another certificate of the same name reads the view")
	}
	if err := d.Check(studio, o.Token+"x"); err == nil {
		t.Error("a wrong token reads the view")
	}
	if err := d.Check(studio, o.Token); err != nil {
		t.Errorf("a wrong token ended the real view: %v", err)
	}
	// Leaving.
	d.Close(studio, o.Token)
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedLeft {
		t.Errorf("after leaving: %q", why)
	}
	if l := d.audit.take(); len(l) != 1 || l[0].Action != "view-close" || !strings.HasPrefix(l[0].Detail, "left") {
		t.Fatalf("audit after leaving: %+v", l)
	}
	d.Close(studio, o.Token) // gone already: nothing
	if len(d.audit.take()) != 0 {
		t.Error("closing twice wrote a line")
	}
}

func TestWrongPasswordsLock(t *testing.T) {
	d := withPassword(t)
	for left := viewpass.MaxTries - 1; left >= 1; left-- {
		_, err := d.try(t, studio, "not the password!")
		var w *WrongError
		if !errors.As(err, &w) || w.Left != left {
			t.Fatalf("wrong try: %v, want %d left", err, left)
		}
	}
	_, err := d.try(t, studio, "not the password!")
	var l *LockedError
	if !errors.As(err, &l) || !l.Until.Equal(d.clock.now().Add(viewpass.FirstLock)) {
		t.Fatalf("the last wrong try: %v", err)
	}
	lines := d.audit.take()
	last := lines[len(lines)-1]
	if len(lines) != viewpass.MaxTries+1 || last.Action != "view-lock" || last.Status != 429 ||
		lines[0].Detail != "wrong password, 4 tries left, asked by web@studio" || lines[0].Status != 401 {
		t.Fatalf("audit: %+v", lines)
	}
	// Locked: not even the right password, and nothing is checked.
	if _, err := d.try(t, studio, password); !errors.As(err, &l) {
		t.Fatalf("the right password while locked: %v", err)
	}
	if locks := d.Locks(); len(locks) != 1 || locks[0].Viewer != "studio" {
		t.Fatalf("locks: %+v", locks)
	}
	// Another machine is not locked out by it.
	attic := Viewer{Name: "attic", CA: "cc:33", Serial: "3003"}
	if _, err := d.try(t, attic, password); err != nil {
		t.Fatalf("another machine while studio is locked: %v", err)
	}
	// A restart keeps the lock: a new service on the same store.
	again := NewService(d.store, d.audit, d.clock.now)
	if _, err := again.Start(garage, studio, nonce(1)); !errors.As(err, &l) {
		t.Fatalf("after a restart: %v", err)
	}
	// The refusals while locked are in the audit log at most once a minute.
	d.audit.take()
	for range 5 {
		_, _ = d.Start(garage, studio, nonce(1))
	}
	if l := d.audit.take(); len(l) > 1 {
		t.Errorf("%d audit lines for one minute of refusals", len(l))
	}
	// When the lock is over, the right password opens a view. What was
	// counted stays counted: the next lock is twice as long.
	d.clock.add(viewpass.FirstLock)
	if _, err := d.try(t, studio, password); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
	if kept := d.store.tries["studio"]; kept.Locks != 1 || len(d.Locks()) != 0 {
		t.Errorf("after a right password: %+v", d.store.tries)
	}
	for range viewpass.MaxTries {
		_, err = d.try(t, studio, "not the password!")
	}
	if !errors.As(err, &l) || !l.Until.Equal(d.clock.now().Add(2*viewpass.FirstLock)) {
		t.Fatalf("the second lock: %v", err)
	}
}

func TestACheckWorksOnceForItsMachine(t *testing.T) {
	d := withPassword(t)
	c, err := d.Start(garage, studio, nonce(5))
	if err != nil {
		t.Fatal(err)
	}
	e := viewpass.Exchange{Viewer: "studio", ViewerCA: studio.CA, Target: garage.Name, TargetCA: garage.CA,
		ViewerNonce: nonce(5), TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter}
	proof, _, _ := viewpass.Proof(password, e)
	// Another machine, or another certificate, can't use it.
	if _, err := d.Open(Viewer{Name: "attic", CA: studio.CA, Serial: studio.Serial}, c.ID, proof, "web"); err != ErrChallenge {
		t.Fatalf("another machine opens studio's check: %v", err)
	}
	// And that try used it up.
	if _, err := d.Open(studio, c.ID, proof, "web"); err != ErrChallenge {
		t.Fatalf("a check used twice: %v", err)
	}
	// A proof seen once opens nothing later: the next check has another nonce.
	c2, _ := d.Start(garage, studio, nonce(5))
	var w *WrongError
	if _, err := d.Open(studio, c2.ID, proof, "web"); !errors.As(err, &w) {
		t.Fatalf("a replayed proof: %v", err)
	}
	// A check that ran out.
	c3, _ := d.Start(garage, studio, nonce(5))
	e.TargetNonce = c3.Nonce
	proof3, _, _ := viewpass.Proof(password, e)
	d.clock.add(viewpass.ChallengeTTL)
	if _, err := d.Open(studio, c3.ID, proof3, "web"); err != ErrChallenge {
		t.Fatalf("a check past its time: %v", err)
	}
	// No more than MaxChallenges under way for one machine.
	for i := range viewpass.MaxChallenges {
		if _, err := d.Start(garage, studio, nonce(5)); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if _, err := d.Start(garage, studio, nonce(5)); err != ErrBusy {
		t.Fatalf("one start too many: %v", err)
	}
	if _, err := d.Start(garage, Viewer{Name: "attic", CA: "cc", Serial: "3"}, nonce(5)); err != nil {
		t.Fatalf("another machine's start: %v", err)
	}
	if _, err := d.Start(garage, Viewer{Name: "laptop", CA: "dd", Serial: "4"}, []byte{1, 2}); err != ErrBadStart {
		t.Fatalf("a short nonce: %v", err)
	}
}

func TestAViewEndsIdleOrAfterItsLongestLife(t *testing.T) {
	d := withPassword(t)
	o, _ := d.try(t, studio, password)
	d.clock.add(viewpass.IdleTime - time.Second)
	if err := d.Check(studio, o.Token); err != nil {
		t.Fatalf("just before the idle time: %v", err)
	}
	d.clock.add(viewpass.IdleTime)
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedIdle {
		t.Fatalf("idle: %q", why)
	}
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedIdle {
		t.Fatalf("asked again: %q", why)
	}
	// Read all the time, it still ends after MaxLife.
	o, err := d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	start := d.clock.now()
	for d.clock.now().Sub(start) < viewpass.MaxLife-10*time.Minute {
		d.clock.add(10 * time.Minute)
		if err := d.Check(studio, o.Token); err != nil {
			t.Fatalf("%v in: %v", d.clock.now().Sub(start), err)
		}
	}
	d.clock.add(10 * time.Minute)
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedRanOut {
		t.Fatalf("after its longest life: %q", why)
	}
	if len(d.Sessions()) != 0 {
		t.Error("an ended view is still listed")
	}
}

func TestViewsEndWithThePasswordTheOwnerOrTheMachine(t *testing.T) {
	d := withPassword(t)
	open := func() Opened {
		t.Helper()
		o, err := d.try(t, studio, password)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := open()
	if err := d.ChangePassword("local", password, "another long password"); err != nil {
		t.Fatal(err)
	}
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedPassword {
		t.Fatalf("after a new password: %q", why)
	}
	if _, err := d.try(t, studio, password); err == nil {
		t.Fatal("the old password still opens a view")
	}
	if err := d.ChangePassword("local", "another long password", password); err != nil {
		t.Fatal(err)
	}
	o = open()
	if err := d.ResetPassword("local", "set without the old one"); err != nil {
		t.Fatal(err)
	}
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedPassword {
		t.Fatalf("after a reset: %q", why)
	}
	if err := d.ChangePassword("local", "set without the old one", password); err != nil {
		t.Fatal(err)
	}
	o = open()
	if err := d.ClearPassword("local", password); err != nil {
		t.Fatal(err)
	}
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedPassword {
		t.Fatalf("after clear: %q", why)
	}
	_ = d.SetPassword("local", password)

	o = open()
	d.audit.take()
	if n := d.End("web", "attic"); n != 0 {
		t.Fatalf("ending a machine that isn't viewing closed %d", n)
	}
	if n := d.End("web", "studio"); n != 1 {
		t.Fatalf("End closed %d", n)
	}
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedByOwner {
		t.Fatalf("after End: %q", why)
	}
	if l := d.audit.take(); len(l) != 1 || !strings.Contains(l[0].Detail, "ended by the owner (web)") {
		t.Fatalf("audit: %+v", l)
	}

	o = open()
	d.Drop("studio", viewpass.EndedRemoved)
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedRemoved {
		t.Fatalf("after the machine was removed: %q", why)
	}

	o = open()
	d.Keep(func(v Viewer) (string, bool) { return viewpass.EndedRemoved, v.Serial != studio.Serial })
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedRemoved {
		t.Fatalf("after its certificate stopped counting: %q", why)
	}
	o = open()
	d.Keep(func(v Viewer) (string, bool) { return viewpass.EndedScope, false })
	if why := ended(d.Check(studio, o.Token)); why != viewpass.EndedScope {
		t.Fatalf("after its scope was lowered: %q", why)
	}
	// Opening again ends the view before it.
	first := open()
	second := open()
	if err := d.Check(studio, first.Token); err == nil {
		t.Error("the view before still reads")
	}
	if err := d.Check(studio, second.Token); err != nil {
		t.Errorf("the new view: %v", err)
	}
}

func TestNoMoreThanMaxSessions(t *testing.T) {
	d := withPassword(t)
	for i := range viewpass.MaxSessions {
		v := Viewer{Name: fmt.Sprintf("m%d", i), CA: "cc", Serial: fmt.Sprint(i)}
		if _, err := d.try(t, v, password); err != nil {
			t.Fatalf("machine %d: %v", i, err)
		}
	}
	if _, err := d.try(t, studio, password); err != ErrFull {
		t.Fatalf("one machine too many: %v", err)
	}
	if n := d.End("local", ""); n != viewpass.MaxSessions {
		t.Fatalf("End closed %d", n)
	}
	if _, err := d.try(t, studio, password); err != nil {
		t.Fatalf("after the others left: %v", err)
	}
}

// Nothing secret is in the audit log: not the password, a proof, a nonce,
// the salt or a token.
func TestAuditHoldsNoSecret(t *testing.T) {
	d := newDeck(t)
	_ = d.SetPassword("local", password)
	c, _ := d.Start(garage, studio, nonce(5))
	proof, _, _ := viewpass.Proof(password, viewpass.Exchange{Viewer: "studio", ViewerCA: studio.CA, Target: garage.Name, TargetCA: garage.CA,
		ViewerNonce: nonce(5), TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter})
	o, err := d.Open(studio, c.ID, proof, "web\n\"x\\")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.try(t, studio, "a wrong password!")
	d.Close(studio, o.Token)
	b64 := base64.StdEncoding.EncodeToString
	var all strings.Builder
	for _, l := range d.audit.take() {
		all.WriteString(l.Device + " " + l.Action + " " + l.Detail + "\n")
	}
	for name, secret := range map[string]string{"password": password, "wrong password": "a wrong password!", "token": o.Token,
		"proof": b64(proof), "nonce": b64(c.Nonce), "salt": b64(c.Salt), "check id": c.ID} {
		if strings.Contains(all.String(), secret) {
			t.Errorf("the audit log holds the %s", name)
		}
	}
	if !strings.Contains(all.String(), "asked by webx@studio") {
		t.Errorf("who asked isn't cleaned: %s", all.String())
	}
}
