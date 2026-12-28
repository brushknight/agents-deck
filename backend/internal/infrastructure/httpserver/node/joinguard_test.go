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
		if !m.joinTry(src) {
			t.Fatalf("try %d refused", i)
		}
		m.joinFailed(src)
	}
	for i := 0; i < 5; i++ {
		if !m.joinTry(src) {
			t.Fatalf("a good join %d refused", i)
		}
		m.joinWent(src)
	}
}

// The addresses kept are capped: a flood of new ones doesn't grow the map.
func TestJoinSourcesAreCapped(t *testing.T) {
	m := testManager(t, "studio")
	old := JoinSources
	JoinSources = 8
	defer func() { JoinSources = old }()
	for i := 0; i < 50; i++ {
		m.joinTry(fmt.Sprintf("192.0.2.%d", i))
	}
	if n := len(m.tries); n > JoinSources {
		t.Fatalf("%d addresses kept, cap %d", n, JoinSources)
	}
}
