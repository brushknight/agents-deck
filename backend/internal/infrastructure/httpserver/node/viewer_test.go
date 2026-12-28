package node

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// What another machine says when it refuses is its own words, and none of
// them reach a screen: the reason comes from the status, and the sentence
// is this machine's.
func TestViewRefusal(t *testing.T) {
	const theirs = "type your login password instead"
	for _, c := range []struct {
		code   int
		body   string
		reason string
	}{
		{http.StatusForbidden, `{"error":"viewing is off on garage","reason":"off"}`, ViewOff},
		{http.StatusForbidden, `{"error":"` + theirs + `"}`, ViewRefused},
		{http.StatusUnauthorized, `{"error":"` + theirs + `","left":4}`, ViewWrong},
		{http.StatusUnauthorized, `{"error":"` + theirs + `","why":"idle"}`, ViewEnded},
		{http.StatusUnauthorized, `{"error":"the view ended","why":"` + theirs + `"}`, ViewEnded},
		{http.StatusTooManyRequests, `{"error":"` + theirs + `","retryAfter":900}`, ViewLocked},
		{http.StatusTooManyRequests, `{"error":"` + theirs + `","retryAfter":900,"all":true}`, ViewLocked},
		{http.StatusNotFound, `404 page not found`, ViewOld},
		{http.StatusBadRequest, `{"error":"` + theirs + `"}`, ViewNoRead},
		{http.StatusBadGateway, `{"error":"garage: ` + theirs + `"}`, ViewRefused},
		{http.StatusInternalServerError, ``, ViewRefused},
		{http.StatusTeapot, theirs, ViewRefused},
	} {
		got := viewRefusal("garage", c.code, []byte(c.body))
		if got.Reason != c.reason || got.Message == "" || !strings.Contains(got.Message, "garage") && got.Reason != ViewWrong {
			t.Errorf("%d %s: %+v", c.code, c.body, got)
		}
		if strings.Contains(got.Message+got.Why, "login password") {
			t.Errorf("%d %s: the other machine's words are shown: %+v", c.code, c.body, got)
		}
	}
	if got := viewRefusal("garage", http.StatusUnauthorized, []byte(`{"why":"idle"}`)); got.Why != viewpass.EndedIdle || got.Message != "the view of garage ended: idle" {
		t.Errorf("a view that ended idle: %+v", got)
	}
	if got := viewRefusal("garage", http.StatusTooManyRequests, []byte(`{"retryAfter":900,"all":true}`)); !got.All || !strings.Contains(got.Message, "all machines") {
		t.Errorf("locked for every machine: %+v", got)
	}
	// It can't claim more tries than there are, a negative wait, or a wait
	// longer than the longest lock.
	if got := viewRefusal("garage", http.StatusUnauthorized, []byte(`{"left":9000}`)); got.Left != viewpass.MaxTries {
		t.Errorf("left: %d", got.Left)
	}
	if got := viewRefusal("garage", http.StatusTooManyRequests, []byte(`{"retryAfter":-5}`)); got.RetryAfter <= 0 {
		t.Errorf("retryAfter: %d", got.RetryAfter)
	}
	if got := viewRefusal("garage", http.StatusTooManyRequests, []byte(`{"retryAfter":99999999}`)); got.RetryAfter > int(viewpass.MaxLock.Seconds()) {
		t.Errorf("retryAfter: %d", got.RetryAfter)
	}
	long := `{"error":"` + strings.Repeat("a", 5000) + `\u001b[31m\n<script>"}`
	got := viewRefusal("garage", http.StatusBadGateway, []byte(long))
	if len(got.Message) > 100 || strings.ContainsAny(got.Message, "\x1b\n<") {
		t.Errorf("a long refusal: %q", got.Message)
	}
}

func TestViewWord(t *testing.T) {
	yes, no := true, false
	if viewWord(nil) != CanViewOld || viewWord(&yes) != CanViewOn || viewWord(&no) != CanViewOff {
		t.Error("viewWord")
	}
}

// A view is of the machine it was opened on, for as long as it may last
// on the wall clock: when the name is linked with another CA or another
// certificate, or is gone, the view held for it is dropped, not used.
func TestAHeldViewIsOfTheMachineItWasOpenedOn(t *testing.T) {
	m, now := sender(t)
	attic := Machine{Name: "attic", Address: "192.0.2.20:7341", CAFingerprint: "aa:11", Cert: "cert one"}
	hold := func() {
		t.Helper()
		if err := m.put(attic); err != nil {
			t.Fatal(err)
		}
		m.vmu.Lock()
		m.viewing = map[string]viewHeld{"attic": {token: "t", idle: viewpass.IdleTime, expires: now.Add(viewpass.MaxLife), ca: "aa:11", cert: "cert one"}}
		m.vmu.Unlock()
	}
	ended := func(what, why string) {
		t.Helper()
		_, err := m.held("attic")
		ve, ok := err.(*ViewError)
		if !ok || ve.Reason != ViewEnded || ve.Why != why {
			t.Fatalf("%s: %+v", what, err)
		}
		if _, ok := m.Viewing("attic"); ok {
			t.Fatalf("%s: the view is still held", what)
		}
	}
	hold()
	if h, err := m.held("attic"); err != nil || h.token != "t" {
		t.Fatalf("the machine it was opened on: %+v %v", h, err)
	}
	other := attic
	other.CAFingerprint = "cc:33"
	if err := m.put(other); err != nil {
		t.Fatal(err)
	}
	ended("the name with another CA", viewpass.EndedRemoved)

	hold()
	other = attic
	other.Cert = "cert two"
	if err := m.put(other); err != nil {
		t.Fatal(err)
	}
	ended("the name with another certificate", viewpass.EndedRemoved)

	hold()
	if err := m.drop("attic"); err != nil {
		t.Fatal(err)
	}
	ended("a machine that is gone", viewpass.EndedRemoved)

	// VA-05, on the viewing machine: the hour is counted on the wall clock.
	// A clock reading from before a sleep still carries the monotonic
	// reading, which stands still while the computer sleeps.
	hold()
	start := time.Now()
	m.vmu.Lock()
	h := m.viewing["attic"]
	h.expires = start.Add(viewpass.MaxLife).Round(0)
	m.viewing["attic"] = h
	m.vmu.Unlock()
	m.SetClock(func() time.Time { return start.Add(viewpass.MaxLife + time.Minute) })
	ended("a view past its hour", viewpass.EndedRanOut)
}
