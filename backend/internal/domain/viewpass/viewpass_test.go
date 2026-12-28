package viewpass

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The proof and the signature are SCRAM-SHA-256's: RFC 7677's example.
func TestRFC7677Vector(t *testing.T) {
	salt := b64(t, "W22ZaJ0SNY7soEsUEjb6gQ==")
	msg := []byte("n=user,r=rOprNGfwEbeRWgbNEkqO," +
		"r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096," +
		"c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0")
	proof, expect, err := proofFor("pencil", salt, 4096, msg)
	if err != nil {
		t.Fatal(err)
	}
	if want := b64(t, "dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ="); !bytes.Equal(proof, want) {
		t.Errorf("proof %x, want %x", proof, want)
	}
	wantSig := b64(t, "6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4=")
	if !bytes.Equal(expect, wantSig) {
		t.Errorf("signature %x, want %x", expect, wantSig)
	}
	// The target's side, from a verifier made of the same keys.
	client, server, _ := keys("pencil", salt, 4096)
	v := Verifier{StoredKey: sum(client), ServerKey: server}
	sig, ok := v.checkFor(proof, msg)
	if !ok || !bytes.Equal(sig, wantSig) {
		t.Errorf("checkFor = %x, %v", sig, ok)
	}
}

func sum(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

const password = "correct horse battery"

func exchange(v Verifier) Exchange {
	return Exchange{Viewer: "studio", ViewerCA: "aa11", Target: "garage", TargetCA: "bb22",
		ViewerNonce: bytes.Repeat([]byte{1}, NonceBytes), TargetNonce: bytes.Repeat([]byte{2}, NonceBytes),
		Salt: v.Salt, Iter: v.Iter}
}

func verifier(t *testing.T) Verifier {
	t.Helper()
	v, err := NewVerifier(password, bytes.Repeat([]byte{7}, SaltBytes), time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Valid() {
		t.Fatal("a new verifier isn't valid")
	}
	return v
}

func TestProofChecksOnlyForItsExchange(t *testing.T) {
	v := verifier(t)
	e := exchange(v)
	proof, expect, err := Proof(password, e)
	if err != nil {
		t.Fatal(err)
	}
	sig, ok := v.Check(proof, e)
	if !ok || !Signed(expect, sig) {
		t.Fatalf("the right password doesn't check: ok=%v", ok)
	}
	if bytes.Contains(proof, []byte(password)) {
		t.Fatal("the proof carries the password")
	}
	wrong, _, _ := Proof("correct horse batterx", e)
	if _, ok := v.Check(wrong, e); ok {
		t.Error("a wrong password checks")
	}
	for name, change := range map[string]func(*Exchange){
		"another target":       func(e *Exchange) { e.Target = "attic" },
		"another target CA":    func(e *Exchange) { e.TargetCA = "cc33" },
		"another viewer":       func(e *Exchange) { e.Viewer = "laptop" },
		"another viewer CA":    func(e *Exchange) { e.ViewerCA = "dd44" },
		"another target nonce": func(e *Exchange) { e.TargetNonce = bytes.Repeat([]byte{3}, NonceBytes) },
		"another viewer nonce": func(e *Exchange) { e.ViewerNonce = bytes.Repeat([]byte{4}, NonceBytes) },
	} {
		other := e
		change(&other)
		if _, ok := v.Check(proof, other); ok {
			t.Errorf("%s: a proof made for one exchange checks for it", name)
		}
	}
	if _, ok := v.Check(proof[:10], e); ok {
		t.Error("a short proof checks")
	}
	if Signed(expect, append([]byte{0}, sig[1:]...)) && sig[0] != 0 {
		t.Error("another signature passes")
	}
	if Signed(nil, nil) {
		t.Error("no signature passes")
	}
}

func TestProofRefusesAnOddChallenge(t *testing.T) {
	v := verifier(t)
	for name, change := range map[string]func(*Exchange){
		"few rounds":     func(e *Exchange) { e.Iter = 1000 },
		"under the kept": func(e *Exchange) { e.Iter = Iterations - 1 },
		"a long salt":    func(e *Exchange) { e.Salt = bytes.Repeat([]byte{7}, SaltBytes+1) },
		"too many":       func(e *Exchange) { e.Iter = MaxIterations + 1 },
		"short salt":     func(e *Exchange) { e.Salt = []byte{1} },
		"no nonce":       func(e *Exchange) { e.TargetNonce = nil },
		"no fingerprint": func(e *Exchange) { e.TargetCA = "" },
		"a line break":   func(e *Exchange) { e.Target = "garage\nx" },
	} {
		e := exchange(v)
		change(&e)
		if _, _, err := Proof(password, e); err == nil {
			t.Errorf("%s: a proof was made", name)
		}
	}
}

func TestPasswordRuleAndBrokenVerifier(t *testing.T) {
	if err := CheckPassword("short"); err != ErrTooShort {
		t.Errorf("short: %v", err)
	}
	if err := CheckPassword("twelve chars"); err != nil {
		t.Errorf("12 characters: %v", err)
	}
	if err := CheckPassword(string(bytes.Repeat([]byte("a"), MaxLength+1))); err != ErrTooLong {
		t.Errorf("long: %v", err)
	}
	if _, err := NewVerifier("short", bytes.Repeat([]byte{7}, SaltBytes), time.Time{}); err == nil {
		t.Error("a short password got a verifier")
	}
	v := verifier(t)
	e := exchange(v)
	proof, _, _ := Proof(password, e)
	for name, bad := range map[string]Verifier{
		"empty":       {},
		"another kdf": {V: 1, KDF: "plain", Iter: v.Iter, Salt: v.Salt, StoredKey: v.StoredKey, ServerKey: v.ServerKey},
		"few rounds":  {V: 1, KDF: KDF, Iter: 1, Salt: v.Salt, StoredKey: v.StoredKey, ServerKey: v.ServerKey},
		"no key":      {V: 1, KDF: KDF, Iter: v.Iter, Salt: v.Salt, ServerKey: v.ServerKey},
	} {
		if bad.Valid() {
			t.Errorf("%s: valid", name)
		}
		if _, ok := bad.Check(proof, e); ok {
			t.Errorf("%s: a proof checks against it", name)
		}
	}
}

func TestLock(t *testing.T) {
	now := time.Unix(10_000, 0)
	var a Attempts
	for i := 1; i < MaxTries; i++ {
		var locked bool
		a, locked = a.Failed(now)
		if locked || a.Left() != MaxTries-i {
			t.Fatalf("try %d: locked=%v left=%d", i, locked, a.Left())
		}
	}
	a, locked := a.Failed(now)
	until, is := a.Locked(now)
	if !locked || !is || !until.Equal(now.Add(FirstLock)) {
		t.Fatalf("the %dth wrong password: locked=%v until=%v", MaxTries, locked, until)
	}
	if _, is := a.Locked(now.Add(FirstLock)); is {
		t.Error("still locked when the lock is over")
	}
	// The next locks are twice as long each, up to MaxLock.
	want := []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, MaxLock, MaxLock}
	for n, d := range want {
		now = a.LockedUntil
		for range MaxTries {
			a, _ = a.Failed(now)
		}
		if got := a.LockedUntil.Sub(now); got != d {
			t.Fatalf("lock %d lasts %v, want %v", n+2, got, d)
		}
	}
	// A day without a wrong password takes nothing back: the next lock is
	// as long as the last.
	now = a.LockedUntil.Add(24 * time.Hour)
	for range MaxTries {
		a, _ = a.Failed(now)
	}
	if got := a.LockedUntil.Sub(now); got != MaxLock {
		t.Errorf("after a quiet day the lock lasts %v", got)
	}
}

func TestEnded(t *testing.T) {
	t0 := time.Unix(50_000, 0)
	if _, ended := Ended(t0, t0, t0.Add(IdleTime-time.Second)); ended {
		t.Error("ended before the idle time")
	}
	if why, ended := Ended(t0, t0, t0.Add(IdleTime)); !ended || why != EndedIdle {
		t.Errorf("idle: %q %v", why, ended)
	}
	last := t0.Add(MaxLife - time.Minute)
	if _, ended := Ended(t0, last, t0.Add(MaxLife-time.Second)); ended {
		t.Error("ended before its longest life")
	}
	if why, ended := Ended(t0, last, t0.Add(MaxLife)); !ended || why != EndedRanOut {
		t.Errorf("ran out: %q %v", why, ended)
	}
}
