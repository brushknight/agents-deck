package httpserver

import (
	"crypto/subtle"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// SessionCookie is the dashboard's session cookie: its value is the
// service's web session secret, set by /login for a one-time code.
const SessionCookie = "agentsterm_session"

// Equal compares a secret in constant time; an empty one matches nothing.
func Equal(a, b string) bool {
	return len(a) > 0 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Logins are one-time, 60-second codes that turn into a web session cookie.
type Logins struct {
	mu    sync.Mutex
	codes map[string]time.Time
}

// Issue is a new code for 60 seconds.
func (l *Logins) Issue() string { return l.IssueFor(60 * time.Second) }

// IssueFor is a new code for ttl; codes past their time are dropped.
func (l *Logins) IssueFor(ttl time.Duration) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.codes == nil {
		l.codes = map[string]time.Time{}
	}
	now := time.Now()
	for c, exp := range l.codes {
		if now.After(exp) {
			delete(l.codes, c)
		}
	}
	c := pki.RandomToken()
	l.codes[c] = now.Add(ttl)
	return c
}

// Redeem spends code: true when it was issued and is still in its time.
func (l *Logins) Redeem(code string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for c, exp := range l.codes {
		if Equal(c, code) {
			delete(l.codes, c)
			return time.Now().Before(exp)
		}
	}
	return false
}

// SafeNext is where /login sends you after it set the session: next when it
// is a path on this dashboard ("/settings"), else "/". Anything that could
// leave the dashboard (another host, a scheme, "//", backslashes, control
// characters) is refused.
func SafeNext(next string) string {
	if next == "" || len(next) > 512 || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") ||
		strings.ContainsAny(next, "\\") {
		return "/"
	}
	for _, c := range next {
		if c < 0x20 || c == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") ||
		strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	return next
}
