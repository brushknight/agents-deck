package node

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func wrongJoin(m *Manager, i int, name, from string) int {
	body, _ := json.Marshal(joinRequest{Code: fmt.Sprintf("WRONG%05d", i), Name: name})
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/node/v1/join", bytes.NewReader(body))
	r.RemoteAddr = from
	m.ServeJoin(w, r)
	return w.Code
}

func joinAuditLines(t *testing.T, m *Manager) []string {
	t.Helper()
	b, err := os.ReadFile(m.Audit.Path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// Was the review's proof that unauthenticated wrong joins fill audit.log
// (S-03): 40 at once from one address wrote 40 lines with the caller's
// 4000-byte name. Now the address gets JoinTries tries, the rest 429, and
// one line for all of them, without the name.
func TestFailedJoinsDontFillTheAudit(t *testing.T) {
	m := testManager(t, "studio")
	name := strings.Repeat("A", 4000)
	const n = 40
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := wrongJoin(m, i, name, "192.0.2.9:40000")
			mu.Lock()
			codes[c]++
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if codes[http.StatusUnauthorized] != JoinTries || codes[http.StatusTooManyRequests] != n-JoinTries {
		t.Fatalf("answers %v: want %d × 401 and %d × 429", codes, JoinTries, n-JoinTries)
	}
	lines := joinAuditLines(t, m)
	if len(lines) != 1 {
		t.Fatalf("%d audit lines for %d failed joins from one address, want 1:\n%s", len(lines), n, strings.Join(lines, "\n"))
	}
	if strings.Contains(lines[0], "AAAA") {
		t.Fatalf("the caller's name is in the audit line: %s", lines[0])
	}
	if !strings.Contains(lines[0], `"device":"192.0.2.9"`) || !strings.Contains(lines[0], `"action":"join"`) {
		t.Fatalf("line: %s", lines[0])
	}
}

// The counts left out of an address's line come with its next one, a
// window later; another address has tries and a line of its own; and an
// address out of tries gets them back when its window ends.
func TestFailedJoinsAreCountedByAddress(t *testing.T) {
	m := testManager(t, "studio")
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	m.SetClock(func() time.Time { return now })
	a, b := "192.0.2.9:40000", "192.0.2.10:40000"
	for i := 0; i < JoinTries+3; i++ {
		wrongJoin(m, i, "bad name!", a)
	}
	if c := wrongJoin(m, 99, "x", b); c != http.StatusUnauthorized {
		t.Fatalf("another address: %d", c)
	}
	if got := len(joinAuditLines(t, m)); got != 2 {
		t.Fatalf("%d lines, want one per address", got)
	}
	now = now.Add(JoinWindow)
	if c := wrongJoin(m, 100, "x", a); c != http.StatusUnauthorized {
		t.Fatalf("a window later: %d, want its tries back", c)
	}
	lines := joinAuditLines(t, m)
	if len(lines) != 3 {
		t.Fatalf("%d lines, want 3", len(lines))
	}
	// The first line had the first failure; this one the rest of that
	// window (9 more failed, 3 refused) and the one now.
	if !strings.Contains(lines[2], `10 joins with a code or token`) || !strings.Contains(lines[2], `3 refused`) {
		t.Fatalf("line: %s", lines[2])
	}
}

// A join that goes through gives its try back: a machine that mistyped
// codes a few times still joins, and joins again later.
func TestAJoinThatWentGivesItsTryBack(t *testing.T) {
	m := testManager(t, "studio")
	src := "192.0.2.9"
	for i := 0; i < JoinTries-1; i++ {
		key, ok := m.joinTry(src)
		if !ok {
			t.Fatalf("try %d refused", i)
		}
		m.joinFailed(key)
	}
	for i := 0; i < 5; i++ {
		key, ok := m.joinTry(src)
		if !ok {
			t.Fatalf("a good join %d refused", i)
		}
		m.joinWent(key)
	}
}

// The sources kept are capped: a flood of new ones doesn't grow the map.
// Once it is full, new sources share the overflow entry, with tries of its
// own; no source in the table loses its count.
func TestJoinSourcesAreCapped(t *testing.T) {
	m := testManager(t, "studio")
	old := JoinSources
	JoinSources = 8
	defer func() { JoinSources = old }()
	for i := 0; i < JoinTries; i++ {
		m.joinTry("192.0.2.200")
	}
	for i := 0; i < 50; i++ {
		m.joinTry(fmt.Sprintf("192.0.2.%d", i))
	}
	if n := len(m.tries); n > JoinSources {
		t.Fatalf("%d sources kept, cap %d", n, JoinSources)
	}
	if _, ok := m.joinTry("192.0.2.200"); ok {
		t.Fatal("the limited source got its tries back when the table filled")
	}
	if key, ok := m.joinTry("192.0.2.99"); ok || key != overflowSource {
		t.Fatalf("a new source while full: %q %v, want the overflow entry, out of tries", key, ok)
	}
}

// Was review #403's R2 proof: a full table gave a limited source its tries
// back. Now it doesn't.
func TestFullTableKeepsALimitedSourceLimited(t *testing.T) {
	m := testManager(t, "studio")
	old := JoinSources
	JoinSources = 8
	t.Cleanup(func() { JoinSources = old })
	for i := 0; i < JoinTries; i++ {
		m.joinTry("192.0.2.9")
	}
	if _, ok := m.joinTry("192.0.2.9"); ok {
		t.Fatal("setup: not limited")
	}
	for i := 0; i < JoinSources; i++ {
		m.joinTry(fmt.Sprintf("2001:db8:%x::1", i+1)) // each its own /64
	}
	if _, ok := m.joinTry("192.0.2.9"); ok {
		t.Fatal("the limited address has its tries back after the table filled with other addresses")
	}
}

// Was review #403's R1 proof: a caller rotating through its IPv6 /64 got
// JoinTries tries and an audit line per address. Now the /64 is one source.
func TestIPv6RotationWithinA64IsOneSource(t *testing.T) {
	m := testManager(t, "studio")
	const n = 3 * 10
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := wrongJoin(m, i, "x", fmt.Sprintf("[2001:db8:1:2::%x]:40000", i+1))
			mu.Lock()
			codes[c]++
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	lines := joinAuditLines(t, m)
	if codes[http.StatusTooManyRequests] != n-JoinTries || len(lines) != 1 {
		t.Fatalf("%d joins from one /64: answers %v, %d audit lines; want 429 after %d and one line", n, codes, len(lines), JoinTries)
	}
	if !strings.Contains(lines[0], `"device":"2001:db8:1:2::/64"`) {
		t.Fatalf("line: %s", lines[0])
	}
}

func TestSourceOf(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.9":            "192.0.2.9",
		"::ffff:192.0.2.9":     "192.0.2.9",
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2::ffff":   "2001:db8:1:2::/64",
		"fe80::1%en0":          "fe80::/64",
		"not an address":       "unknown address",
	} {
		if got := sourceOf(in); got != want {
			t.Errorf("sourceOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// Past JoinAuditLines per-source lines in a window, the rest are added up
// and written as one line with the first audit after the window.
func TestJoinAuditLinesAreCappedInAll(t *testing.T) {
	m := testManager(t, "studio")
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	m.SetClock(func() time.Time { return now })
	const sources = 50
	for i := 0; i < sources; i++ {
		key, _ := m.joinTry(fmt.Sprintf("192.0.2.%d", i))
		m.joinFailed(key)
	}
	if got := len(joinAuditLines(t, m)); got != JoinAuditLines {
		t.Fatalf("%d lines in one window, want %d", got, JoinAuditLines)
	}
	now = now.Add(JoinWindow)
	key, _ := m.joinTry("198.51.100.1")
	m.joinFailed(key)
	lines := joinAuditLines(t, m)
	if len(lines) != JoinAuditLines+2 {
		t.Fatalf("%d lines, want %d", len(lines), JoinAuditLines+2)
	}
	combined := lines[JoinAuditLines]
	want := fmt.Sprintf("%d failed joins and 0 refused for too many tries, from %d other sources", sources-JoinAuditLines, sources-JoinAuditLines)
	if !strings.Contains(combined, `"device":"other addresses"`) || !strings.Contains(combined, want) {
		t.Fatalf("combined line: %s\nwant %q", combined, want)
	}
}
