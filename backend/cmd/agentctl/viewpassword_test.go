package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

func TestGeneratedPasswordPassesTheRule(t *testing.T) {
	p, err := generatedPassword(bytes.NewReader(bytes.Repeat([]byte{0, 31, 32, 200, 255}, 5)))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^([a-z2-9]{5}-){4}[a-z2-9]{5}$`).MatchString(p) {
		t.Fatalf("generated %q", p)
	}
	if err := viewpass.CheckPassword(p); err != nil {
		t.Fatalf("%q: %v", p, err)
	}
	if _, err := generatedPassword(bytes.NewReader(nil)); err == nil {
		t.Error("no random bytes, and still a password")
	}
}

func TestViewStatusLine(t *testing.T) {
	if l := viewStatusLine(nil); !strings.Contains(l, "can't be viewed") {
		t.Error(l)
	}
	if l := viewStatusLine(&viewsvc.Status{}); !strings.Contains(l, "viewing is off") {
		t.Error(l)
	}
	if l := viewStatusLine(&viewsvc.Status{Set: true, Since: time.Date(2026, 12, 12, 10, 0, 0, 0, time.Local)}); !strings.Contains(l, "12 Dec 2026") {
		t.Error(l)
	}
	first := viewStatusLine(&viewsvc.Status{Set: true, Since: time.Now(), First: time.Now(), FirstBy: "local"})
	if !strings.Contains(first, "viewing was turned on") || !strings.Contains(first, "(by local)") {
		t.Error(first)
	}
	// A mark is said also while no password is set: reset, then clear.
	off := viewStatusLine(&viewsvc.Status{Reset: time.Now(), ResetBy: "local"})
	if !strings.Contains(off, "viewing is off") || !strings.Contains(off, "reset without the old one (by local)") {
		t.Error(off)
	}
	reset := viewStatusLine(&viewsvc.Status{Set: true, Since: time.Now(), Reset: time.Now(), ResetBy: "local"})
	if !strings.Contains(reset, "reset without the old one (by local)") || !strings.Contains(reset, "view-password reset") {
		t.Error(reset)
	}
}
