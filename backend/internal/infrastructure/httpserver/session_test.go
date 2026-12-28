package httpserver

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A login code lasts 60 seconds, is spent by its first use, and expired
// codes are dropped when the next one is issued.
func TestLoginCodesLastSixtySeconds(t *testing.T) {
	var l Logins
	c := l.Issue()
	if exp := l.codes[c]; time.Until(exp) <= 55*time.Second || time.Until(exp) > 60*time.Second {
		t.Fatalf("a code lasts %v, want 60s", time.Until(exp))
	}
	if !l.Redeem(c) || l.Redeem(c) {
		t.Fatal("a code is good once")
	}
	old := l.IssueFor(-time.Second)
	l.Issue()
	if _, ok := l.codes[old]; ok || len(l.codes) != 1 {
		t.Fatalf("expired code kept: %d codes", len(l.codes))
	}
	if l.Redeem("") || l.Redeem(old) {
		t.Fatal("an empty or dropped code redeemed")
	}
}

func TestEqualNeedsASecret(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"s3cret", "s3cret", true}, {"", "", false}, {"s3cret", "s3cre", false}, {"s3cre", "s3cret", false}, {"a", "b", false}} {
		if got := Equal(c.a, c.b); got != c.want {
			t.Errorf("Equal(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// The dashboard listens on 127.0.0.1 only: any other address is refused
// before it starts.
func TestLoopbackOnly(t *testing.T) {
	for _, a := range []string{"127.0.0.1:7340", "127.0.0.1:1"} {
		if err := LoopbackOnly(a); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
	for _, a := range []string{"", ":7340", "0.0.0.0:7340", "192.0.2.10:7340", "localhost:7340", "[::1]:7340", "127.0.0.10:7340",
		"127.0.0.1", " 127.0.0.1:7340", "[::]:7340"} {
		if err := LoopbackOnly(a); err == nil {
			t.Errorf("%q accepted", a)
		}
	}
}

// A session is its cookie's value and its page key, both made at the login
// and neither kept in the clear; a second login is another session.
func TestSessionsNeedBothHalves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web-sessions.json")
	s := &Sessions{Path: path}
	v1, k1, err := s.Start()
	if err != nil || len(v1) != 64 || len(k1) != 64 || v1 == k1 {
		t.Fatalf("start: %q %q %v", v1, k1, err)
	}
	v2, k2, _ := s.Start()
	if v1 == v2 || k1 == k2 {
		t.Fatal("two logins share a session")
	}
	for name, c := range map[string][2]string{
		"no key": {v1, ""}, "no cookie": {"", k1}, "another session's key": {v1, k2}, "the halves swapped": {k1, v1},
		"the cookie as the key": {v1, v1}, "the key's hash": {v1, hashOf(k1)}, "the cookie's hash": {hashOf(v1), k1},
	} {
		if ok, _ := s.Check(c[0], c[1]); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	if ok, renew := s.Check(v1, k1); !ok || renew {
		t.Fatalf("the session itself: %v, cookie sent again %v", ok, renew)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{v1, k1, v2, k2} {
		if strings.Contains(string(b), secret) {
			t.Fatal("the file holds a session's secret in the clear")
		}
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Errorf("the file's mode: %v", st.Mode().Perm())
	}
	// A restart keeps the sessions.
	again := &Sessions{Path: path}
	if ok, _ := again.Check(v2, k2); !ok || again.Count() != 2 {
		t.Fatalf("after a restart: %v, %d sessions", ok, again.Count())
	}
	// A file that can't be read ends them all: nothing is guessed.
	if err := os.WriteFile(path, []byte(`[{"id":"`), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := &Sessions{Path: path}
	if ok, _ := broken.Check(v1, k1); ok || broken.Count() != 0 {
		t.Fatal("a broken file kept a session")
	}
	if err := os.WriteFile(path, []byte(`[null,{"id":"","key":""},{"id":"ab","key":"cd"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if empty := (&Sessions{Path: path}); empty.Count() != 0 {
		t.Fatal("entries without hashes were kept")
	} else if ok, _ := empty.Check("", ""); ok {
		t.Fatal("an empty cookie and key opened an empty entry")
	}
}

// A session ends 7 days after its last request and 30 days after its
// login; each request moves the 7 days on, and the cookie is due again
// once a day.
func TestSessionsSlideAndExpire(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := &Sessions{Now: func() time.Time { return now }}
	v, k, _ := s.Start()
	now = now.Add(23 * time.Hour)
	if ok, renew := s.Check(v, k); !ok || renew {
		t.Fatalf("after 23 hours: %v, cookie again %v", ok, renew)
	}
	now = now.Add(2 * time.Hour)
	if ok, renew := s.Check(v, k); !ok || !renew {
		t.Fatalf("after a day: %v, cookie again %v", ok, renew)
	}
	if _, renew := s.Check(v, k); renew {
		t.Fatal("the cookie is sent again with every request")
	}
	// Used every 6 days, it lives to day 30 and no further.
	start := now.Add(-25 * time.Hour)
	for now.Add(6*24*time.Hour).Sub(start) < SessionMax {
		now = now.Add(6 * 24 * time.Hour)
		if ok, _ := s.Check(v, k); !ok {
			t.Fatalf("a session in use ended after %v", now.Sub(start))
		}
	}
	now = start.Add(SessionMax)
	if ok, _ := s.Check(v, k); ok || s.Count() != 0 {
		t.Fatal("a session outlived its 30 days")
	}
	// Left alone, it ends after 7 days.
	v, k, _ = s.Start()
	now = now.Add(SessionIdle - time.Second)
	if ok, _ := s.Check(v, k); !ok {
		t.Fatal("ended before its 7 days")
	}
	now = now.Add(SessionIdle)
	if ok, _ := s.Check(v, k); ok {
		t.Fatal("an unused session outlived its 7 days")
	}
	// A wrong key doesn't keep a session alive.
	v, k, _ = s.Start()
	for i := 0; i < 3; i++ {
		now = now.Add(3 * 24 * time.Hour)
		s.Check(v, "guess")
	}
	if ok, _ := s.Check(v, k); ok {
		t.Fatal("requests without the key kept the session alive")
	}
}

// At most MaxSessions are kept: one more ends the one used longest ago.
func TestSessionsAreCapped(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := &Sessions{Now: func() time.Time { return now }}
	type pair struct{ v, k string }
	var all []pair
	for i := 0; i < MaxSessions; i++ {
		now = now.Add(time.Minute)
		v, k, _ := s.Start()
		all = append(all, pair{v, k})
	}
	now = now.Add(time.Minute)
	s.Check(all[0].v, all[0].k) // the first is in use: the second is now the one used longest ago
	s.Start()
	if s.Count() != MaxSessions {
		t.Fatalf("%d sessions", s.Count())
	}
	if ok, _ := s.Check(all[0].v, all[0].k); !ok {
		t.Error("the session in use was dropped")
	}
	if ok, _ := s.Check(all[1].v, all[1].k); ok {
		t.Error("the session used longest ago was kept")
	}
}

// A ticket opens one request of its own session, for 30 seconds.
func TestSessionTickets(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := &Sessions{Now: func() time.Time { return now }}
	v1, _, _ := s.Start()
	v2, _, _ := s.Start()
	if s.Ticket("") != "" || s.Ticket("nobody") != "" {
		t.Fatal("a ticket without a session")
	}
	tk := s.Ticket(v1)
	if ok, _ := s.CheckTicket(v1, ""); ok {
		t.Fatal("no ticket accepted")
	}
	if ok, _ := s.CheckTicket(v2, tk); ok {
		t.Fatal("a ticket opened another session")
	}
	if ok, _ := s.CheckTicket(v1, tk); ok {
		t.Fatal("a ticket tried with another session wasn't spent")
	}
	// A value that is no session's spends nothing: a cookie another port
	// set, sent before the real one, doesn't cost the stream its ticket.
	tk = s.Ticket(v1)
	if ok, _ := s.CheckTicket("tossed", tk); ok {
		t.Fatal("a ticket opened no session's value")
	}
	if ok, _ := s.CheckTicket(v1, tk); !ok {
		t.Fatal("a fresh ticket refused")
	}
	if ok, _ := s.CheckTicket(v1, tk); ok {
		t.Fatal("a ticket worked twice")
	}
	tk = s.Ticket(v1)
	now = now.Add(31 * time.Second)
	if ok, _ := s.CheckTicket(v1, tk); ok {
		t.Fatal("a ticket outlived its 30 seconds")
	}
	// A session's tickets end with it.
	tk = s.Ticket(v1)
	s.End(v1)
	if ok, _ := s.CheckTicket(v1, tk); ok {
		t.Fatal("a ticket outlived its session")
	}
	tk = s.Ticket(v2)
	if n, err := s.EndAll(); n != 1 || err != nil {
		t.Fatalf("end all: %d %v", n, err)
	}
	if ok, _ := s.CheckTicket(v2, tk); ok || s.Count() != 0 {
		t.Fatal("a ticket outlived end-all")
	}
}

// The cookie's name carries the dashboard's port.
func TestSessionCookieName(t *testing.T) {
	for addr, want := range map[string]string{
		"127.0.0.1:7340": "agentsterm_session_7340", "127.0.0.1:7777": "agentsterm_session_7777", "": "agentsterm_session_0",
	} {
		if got := SessionCookie(addr); got != want {
			t.Errorf("SessionCookie(%q) = %q, want %q", addr, got, want)
		}
	}
}
