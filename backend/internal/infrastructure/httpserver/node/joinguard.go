package node

// Joins that don't go through: POST /node/v1/join is served without a
// certificate, so anyone who can reach the device listener can send one.
// Each address gets JoinTries tries a JoinWindow; past that it gets 429 at
// once until the window ends. A join that goes through gives its try back.
//
// What didn't go through is audited per address, at most one line a
// JoinWindow, with a count, and never with what the caller sent (its name
// can be any text): "join" under the address, e.g.
//
//	{"device": "192.0.2.9", "action": "join", "status": 401,
//	 "detail": "3 joins with a code or token that didn't work (expired, used, wrong or for a name in dispute), 0 refused for too many tries, since the last line"}
//
// Counts that come after an address's last line are written with its next
// one, so a burst that ends inside a window shows up the next time.

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var (
	// JoinWindow is how long an address's tries and audit line last.
	JoinWindow = time.Minute
	// JoinTries is how many joins an address may send a JoinWindow that
	// don't go through, those under way included.
	JoinTries = 10
	// JoinSources caps the addresses kept. When it is reached, the ones
	// whose window ended go; if none did, all go (a flood of addresses
	// starts them over rather than growing the map without end).
	JoinSources = 4096
)

// joinGuard is the Manager's part for join tries.
type joinGuard struct {
	jmu   sync.Mutex
	tries map[string]*joinTries
}

type joinTries struct {
	start   time.Time // the window began
	n       int       // tries in this window not given back
	failed  int       // not audited yet: didn't go through
	refused int       // not audited yet: 429, too many tries
	logged  time.Time // the last audit line (zero: none)
}

// joinSource is the address a join came from, without its port.
func joinSource(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host == "" {
		return "unknown address"
	}
	return host
}

// joinTry takes a try for src. false: src used its tries this window (the
// refusal is counted for the audit line).
func (m *Manager) joinTry(src string) bool {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	now := m.clock()
	t := m.joinEntry(src, now)
	if t.n >= JoinTries {
		t.refused++
		return false
	}
	t.n++
	return true
}

// joinWent gives src's try back: its join went through.
func (m *Manager) joinWent(src string) {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	if t := m.tries[src]; t != nil && t.n > 0 {
		t.n--
	}
}

// joinFailed counts a join from src that didn't go through, and writes the
// address's audit line when one is due.
func (m *Manager) joinFailed(src string) {
	m.jmu.Lock()
	t := m.joinEntry(src, m.clock())
	t.failed++
	m.jmu.Unlock()
	m.joinAudit(src, http.StatusUnauthorized)
}

// joinRefused writes src's audit line when one is due (joinTry counted the
// refusal).
func (m *Manager) joinRefused(src string) { m.joinAudit(src, http.StatusTooManyRequests) }

func (m *Manager) joinAudit(src string, code int) {
	m.jmu.Lock()
	now := m.clock()
	t := m.joinEntry(src, now)
	if !t.logged.IsZero() && now.Sub(t.logged) >= 0 && now.Sub(t.logged) < JoinWindow {
		m.jmu.Unlock()
		return
	}
	failed, refused := t.failed, t.refused
	t.failed, t.refused, t.logged = 0, 0, now
	m.jmu.Unlock()
	m.audit(src, "join", code, fmt.Sprintf("%d %s with a code or token that didn't work (expired, used, wrong or for a name in dispute), %d refused for too many tries, since the last line",
		failed, plural(failed, "join"), refused))
}

// joinEntry is src's entry, its window started again when the last one
// ended. The caller holds jmu.
func (m *Manager) joinEntry(src string, now time.Time) *joinTries {
	t := m.tries[src]
	if t == nil {
		if m.tries == nil {
			m.tries = map[string]*joinTries{}
		}
		if len(m.tries) >= JoinSources {
			for k, x := range m.tries {
				if d := now.Sub(x.start); d < 0 || d >= JoinWindow {
					delete(m.tries, k)
				}
			}
			if len(m.tries) >= JoinSources {
				clear(m.tries)
			}
		}
		t = &joinTries{start: now}
		m.tries[src] = t
	}
	if d := now.Sub(t.start); d < 0 || d >= JoinWindow {
		t.start, t.n = now, 0
	}
	return t
}

// joinWait is the Retry-After for an address out of tries: the seconds
// until its window ends, at least 1.
func (m *Manager) joinWait(src string) string {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	s := 1
	if t := m.tries[src]; t != nil {
		if left := JoinWindow - m.clock().Sub(t.start); left > time.Second {
			s = int((left + time.Second - 1) / time.Second)
		}
	}
	return strconv.Itoa(s)
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
