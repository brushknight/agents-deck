package httpserver

import (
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
