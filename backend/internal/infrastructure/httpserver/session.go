package httpserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// The dashboard's sessions.
//
// A browser sends a cookie for 127.0.0.1 to every port of 127.0.0.1, so
// another program listening there (a container's forwarded port, another
// user's server) sees the dashboard's cookie whenever the browser visits
// it. The cookie alone therefore opens nothing. A session has two halves:
//
//   - the cookie (HttpOnly, SameSite=Strict), which the browser sends by
//     itself, and
//   - the page key, which the login page keeps in localStorage and the
//     dashboard's own scripts send in the X-Deck-Key header. localStorage
//     belongs to one origin, port included: no other port ever gets it.
//
// Both are made by one login (POST /session with a one-time code), are
// kept here only as SHA-256 hashes, and end together: after SessionIdle
// without a request, SessionMax after the login, at a logout, or when
// every session is ended.

// SessionCookiePrefix starts the session cookie's name; the dashboard's
// port follows (SessionCookie), so two decks on one computer keep theirs
// apart.
const SessionCookiePrefix = "agentsterm_session_"

// KeyHeader carries the page key on every API request.
const KeyHeader = "X-Deck-Key"

const (
	// SessionIdle ends a session this long after its last request. Each
	// request moves it on (sliding).
	SessionIdle = 7 * 24 * time.Hour
	// SessionMax ends a session this long after its login, used or not.
	SessionMax = 30 * 24 * time.Hour
	// MaxSessions is how many are kept; a login past it ends the one used
	// longest ago.
	MaxSessions = 20
	// cookieRenew: the cookie is sent again once it is this old, so it
	// lives as long as the session does.
	cookieRenew = 24 * time.Hour
	// ticketTTL is how long a ticket for an event stream can be used.
	ticketTTL = 30 * time.Second
	// seenSaved: a session's last use is written to disk at most this often.
	seenSaved = 10 * time.Minute
)

// SessionCookie is the session cookie's name on the dashboard at addr
// (127.0.0.1:7340: agentsterm_session_7340).
//
// It can't be a __Host- cookie: those must be Secure, and Safari (the
// macOS app's web view) keeps no Secure cookie from plain http, loopback
// included.
func SessionCookie(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = "0"
	}
	return SessionCookiePrefix + port
}

type webSession struct {
	ID      string    `json:"id"`  // SHA-256 of the cookie's value, hex
	Key     string    `json:"key"` // SHA-256 of the page key, hex
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
	Cookie  time.Time `json:"cookie"` // when the cookie was last sent

	saved time.Time // Seen as it is on disk
}

type ticket struct {
	session string // its ID
	expires time.Time
}

// Sessions are the dashboard's sessions. The zero value keeps them in
// memory; with Path they are also kept in a 0600 file, as hashes, so a
// restart of the service doesn't end them.
type Sessions struct {
	Path string
	Now  func() time.Time // nil: time.Now

	mu      sync.Mutex
	loaded  bool
	list    map[string]*webSession // by ID
	tickets map[string]ticket      // by SHA-256 of the ticket
}

func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// load reads the file once. A file that can't be read ends every session:
// nothing is guessed.
func (s *Sessions) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	s.list, s.tickets = map[string]*webSession{}, map[string]ticket{}
	if s.Path == "" {
		return
	}
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return
	}
	var list []*webSession
	if err := json.Unmarshal(b, &list); err != nil {
		log.Printf("web: the dashboard's sessions can't be read, so every browser logs in again: %v", err)
		return
	}
	for _, x := range list {
		if x != nil && len(x.ID) == 64 && len(x.Key) == 64 {
			x.saved = x.Seen
			s.list[x.ID] = x
		}
	}
	s.prune()
}

// alive: the session is within both of its times.
func (s *Sessions) alive(x *webSession, now time.Time) bool {
	return now.Sub(x.Seen) < SessionIdle && now.Sub(x.Created) < SessionMax
}

// prune drops the sessions past their time and the tickets past theirs.
// mu held. It reports whether a session went.
func (s *Sessions) prune() bool {
	now, went := s.now(), false
	for id, x := range s.list {
		if !s.alive(x, now) {
			delete(s.list, id)
			went = true
		}
	}
	for h, t := range s.tickets {
		if _, ok := s.list[t.session]; !ok || !now.Before(t.expires) {
			delete(s.tickets, h)
		}
	}
	return went
}

// save writes the sessions. mu held.
func (s *Sessions) save() error {
	if s.Path == "" {
		return nil
	}
	list := make([]*webSession, 0, len(s.list))
	for _, x := range s.list {
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created.Before(list[j].Created) })
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := filestore.Write(s.Path, b); err != nil {
		return err
	}
	for _, x := range list {
		x.saved = x.Seen
	}
	return nil
}

// Start begins a session after a login: the cookie's value and the page
// key, each made here and never kept in the clear.
func (s *Sessions) Start() (value, key string, err error) {
	value, key = pki.RandomToken(), pki.RandomToken()
	if len(value) < 32 || len(key) < 32 {
		return "", "", errors.New("no random bytes for a session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.prune()
	for len(s.list) >= MaxSessions { // the one used longest ago makes room
		var oldest *webSession
		for _, x := range s.list {
			if oldest == nil || x.Seen.Before(oldest.Seen) {
				oldest = x
			}
		}
		delete(s.list, oldest.ID)
	}
	now := s.now().UTC()
	x := &webSession{ID: hashOf(value), Key: hashOf(key), Created: now, Seen: now, Cookie: now}
	s.list[x.ID] = x
	if err := s.save(); err != nil {
		delete(s.list, x.ID)
		return "", "", err
	}
	return value, key, nil
}

// find is the live session of a cookie value, or nil. mu held, loaded.
func (s *Sessions) find(value string) *webSession {
	if value == "" {
		return nil
	}
	x := s.list[hashOf(value)]
	if x == nil {
		return nil
	}
	if !s.alive(x, s.now()) {
		delete(s.list, x.ID)
		_ = s.save()
		return nil
	}
	return x
}

// touch moves the session on. renew: its cookie is due to be sent again.
// mu held.
func (s *Sessions) touch(x *webSession) (renew bool) {
	now := s.now().UTC()
	x.Seen = now
	if now.Sub(x.Cookie) >= cookieRenew {
		x.Cookie, renew = now, true
	}
	if renew || now.Sub(x.saved) >= seenSaved {
		_ = s.save()
	}
	return renew
}

// Check says whether value and key are the two halves of one live
// session, and moves it on. renew: send the cookie again, so it lasts as
// long as the session.
func (s *Sessions) Check(value, key string) (ok, renew bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	x := s.find(value)
	if x == nil || key == "" || subtle.ConstantTimeCompare([]byte(hashOf(key)), []byte(x.Key)) != 1 {
		return false, false
	}
	return true, s.touch(x)
}

// Ticket is a one-time pass for one request of the session that Check just
// accepted: an event stream, which a browser opens without the page's
// headers. "" when the cookie's session is gone.
func (s *Sessions) Ticket(value string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.prune()
	x := s.find(value)
	if x == nil {
		return ""
	}
	t := pki.RandomToken()
	if len(s.tickets) >= 64*MaxSessions { // never many: each lasts 30 seconds
		clear(s.tickets)
	}
	s.tickets[hashOf(t)] = ticket{session: x.ID, expires: s.now().Add(ticketTTL)}
	return t
}

// CheckTicket spends a ticket: true when it was made for the session of
// this cookie value and is still in its time. The session moves on. A
// value that is no live session's spends nothing.
func (s *Sessions) CheckTicket(value, tk string) (ok, renew bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	x := s.find(value)
	if x == nil || tk == "" {
		return false, false
	}
	h := hashOf(tk)
	t, found := s.tickets[h]
	if !found {
		return false, false
	}
	delete(s.tickets, h)
	if t.session != x.ID || !s.now().Before(t.expires) {
		return false, false
	}
	return true, s.touch(x)
}

// End ends the session of a cookie value (a logout).
func (s *Sessions) End(value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if _, ok := s.list[hashOf(value)]; ok {
		delete(s.list, hashOf(value))
		s.prune()
		_ = s.save()
	}
}

// EndAll ends every session, and says how many there were.
func (s *Sessions) EndAll() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.prune()
	n := len(s.list)
	s.list, s.tickets = map[string]*webSession{}, map[string]ticket{}
	return n, s.save()
}

// Count is how many sessions are live.
func (s *Sessions) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.prune()
	return len(s.list)
}

// SessionsWith is a store in memory that holds one session with a cookie
// value and a page key given to it: for tests.
func SessionsWith(value, key string) *Sessions {
	s := &Sessions{}
	s.load()
	now := time.Now().UTC()
	s.list[hashOf(value)] = &webSession{ID: hashOf(value), Key: hashOf(key), Created: now, Seen: now, Cookie: now}
	return s
}

// Equal compares a secret in constant time; an empty one matches nothing.
func Equal(a, b string) bool {
	return len(a) > 0 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Logins are one-time, 60-second codes that turn into a dashboard session.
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
