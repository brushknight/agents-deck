package node

// Joins that don't go through: POST /node/v1/join is served without a
// certificate, so anyone who can reach the device listener can send one.
//
// Tries are counted by source: an IPv4 address, or an IPv6 /64 (one host
// can pick any address in its /64, so the /64 is what it holds). Each
// source gets JoinTries tries a JoinWindow; past that it gets 429 at once
// until the window ends. A join that goes through gives its try back.
//
// The table of sources holds at most JoinSources. Sources whose window
// ended make room; when none did, every new source shares one overflow
// entry, with tries and an audit line of its own. No source's count is
// ever dropped while its window lasts, so filling the table never gives a
// limited source its tries back.
//
// What didn't go through is audited per source, at most one line a
// JoinWindow, with a count, and never with what the caller sent (its name
// can be any text): "join" under the source, e.g.
//
//	{"device": "192.0.2.9", "action": "join", "status": 401,
//	 "detail": "3 joins with a code or token that didn't work (expired, used, wrong or for a name in dispute), 0 refused for too many tries, since the last line"}
//
// At most JoinAuditLines such lines are written a JoinWindow in all. Past
// that, the sources' counts are added up and written as one line with the
// first audit after the window ends: "M failed joins and R refused, from K
// other sources". Counts
// that come after a source's last line are written with its next one.

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

var (
	// JoinWindow is how long a source's tries and audit line last.
	JoinWindow = time.Minute
	// JoinTries is how many joins a source may send a JoinWindow that
	// don't go through, those under way included.
	JoinTries = 10
	// JoinSources caps the sources kept (see overflowSource).
	JoinSources = 4096
	// JoinAuditLines caps the per-source audit lines a JoinWindow, in all.
	JoinAuditLines = 20
)

// overflowSource is the shared entry for new sources while the table is
// full of sources still inside their window.
const overflowSource = "other addresses (too many at once)"

// joinGuard is the Manager's part for join tries.
type joinGuard struct {
	jmu      sync.Mutex
	tries    map[string]*joinTries
	overflow *joinTries
	// The audit lines of the current window, in all, and what was left
	// out of them for the combined line.
	linesStart time.Time
	lines      int
	others     struct{ failed, refused, sources int }
}

type joinTries struct {
	start   time.Time // the window began
	n       int       // tries in this window not given back
	failed  int       // not audited yet: didn't go through
	refused int       // not audited yet: 429, too many tries
	logged  time.Time // the last audit line (zero: none)
}

// joinSource is the source a join came from: its IPv4 address, or the /64
// of its IPv6 address.
func joinSource(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return sourceOf(host)
}

func sourceOf(host string) string {
	a, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown address"
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return "unknown address"
	}
	return p.String()
}

// joinTry takes a try for src. key is the entry it was counted in (src,
// or the overflow entry), for joinWent and joinFailed. ok false: that
// entry used its tries this window (the refusal is counted for the audit
// line).
func (m *Manager) joinTry(src string) (key string, ok bool) {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	key, t := m.joinEntry(src, m.clock())
	if t.n >= JoinTries {
		t.refused++
		return key, false
	}
	t.n++
	return key, true
}

// joinWent gives key's try back: its join went through.
func (m *Manager) joinWent(key string) {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	if t := m.lookup(key); t != nil && t.n > 0 {
		t.n--
	}
}

// joinFailed counts a join under key that didn't go through, and writes the
// audit lines that are due.
func (m *Manager) joinFailed(key string) {
	m.jmu.Lock()
	if t := m.lookup(key); t != nil {
		t.failed++
	}
	m.jmu.Unlock()
	m.joinAudit(key, http.StatusUnauthorized)
}

// joinRefused writes the audit lines that are due (joinTry counted the
// refusal).
func (m *Manager) joinRefused(key string) { m.joinAudit(key, http.StatusTooManyRequests) }

func (m *Manager) joinAudit(key string, code int) {
	type line struct {
		device string
		code   int
		detail string
	}
	var out []line
	m.jmu.Lock()
	now := m.clock()
	if d := now.Sub(m.linesStart); m.linesStart.IsZero() || d < 0 || d >= JoinWindow {
		if o := m.others; o.sources > 0 {
			out = append(out, line{"other addresses", http.StatusUnauthorized, fmt.Sprintf("%d failed %s and %d refused for too many tries, from %d other %s, in the minute before (more than %d sources this minute)",
				o.failed, plural(o.failed, "join"), o.refused, o.sources, plural(o.sources, "source"), JoinAuditLines)})
		}
		m.linesStart, m.lines, m.others = now, 0, struct{ failed, refused, sources int }{}
	}
	t := m.lookup(key)
	if t != nil && (t.logged.IsZero() || now.Sub(t.logged) < 0 || now.Sub(t.logged) >= JoinWindow) {
		failed, refused := t.failed, t.refused
		t.failed, t.refused, t.logged = 0, 0, now
		if m.lines < JoinAuditLines {
			m.lines++
			out = append(out, line{key, code, fmt.Sprintf("%d %s with a code or token that didn't work (expired, used, wrong or for a name in dispute), %d refused for too many tries, since the last line",
				failed, plural(failed, "join"), refused)})
		} else {
			m.others.failed += failed
			m.others.refused += refused
			m.others.sources++
		}
	}
	m.jmu.Unlock()
	for _, l := range out {
		m.audit(l.device, "join", l.code, l.detail)
	}
}

// lookup is key's entry, if any. The caller holds jmu.
func (m *Manager) lookup(key string) *joinTries {
	if key == overflowSource {
		return m.overflow
	}
	return m.tries[key]
}

// joinEntry is src's entry and its key (src, or the overflow entry when
// the table is full), its window started again when the last one ended.
// The caller holds jmu.
func (m *Manager) joinEntry(src string, now time.Time) (string, *joinTries) {
	key, t := src, m.tries[src]
	if t == nil {
		if m.tries == nil {
			m.tries = map[string]*joinTries{}
		}
		if len(m.tries) >= JoinSources {
			for k, x := range m.tries { // the ones whose window ended make room
				if d := now.Sub(x.start); d < 0 || d >= JoinWindow {
					delete(m.tries, k)
				}
			}
		}
		if len(m.tries) >= JoinSources {
			if m.overflow == nil {
				m.overflow = &joinTries{start: now}
			}
			key, t = overflowSource, m.overflow
		} else {
			t = &joinTries{start: now}
			m.tries[src] = t
		}
	}
	if d := now.Sub(t.start); d < 0 || d >= JoinWindow {
		t.start, t.n = now, 0
	}
	return key, t
}

// joinWait is the Retry-After for an entry out of tries: the seconds until
// its window ends, at least 1.
func (m *Manager) joinWait(key string) string {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	s := 1
	if t := m.lookup(key); t != nil {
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
