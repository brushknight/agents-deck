// Package view is the service for viewing a machine from another machine
// of its workspace: the view password this machine's owner sets, and what
// follows from it. A machine without a view password can't be viewed.
//
// The password is an extra gate on top of the machines' link (TLS 1.3 and a
// device certificate): the service is asked only for a machine the link
// already let in. A right password opens a view (sessions.go): short,
// read-only, and for that machine's certificate alone. Setting and clearing the password is for this computer
// only; the transports that reach those calls are the unix socket and the
// dashboard on 127.0.0.1.
//
// A password that is set is changed or cleared only with that password.
// Every agent on this machine can reach the unix socket, and a member of
// the workspace can prompt those agents from its own machine: without the
// question, one prompt would replace the password. ResetPassword is the
// way out for an owner who forgot it. It asks nothing, so it is loud: it
// ends every view, lifts no lock, and tells the owner for a day. It does
// not stop a program that runs as the owner: that one can also delete the
// file. It makes sure the owner hears of it.
package view

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/audit"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/viewstore"
	"github.com/brushknight/agents-deck/backend/internal/domain/throttle"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// Service keeps the view password's verifier and checks proofs against it.
type Service struct {
	store viewstore.Store
	log   audit.Audit // nil: no audit log
	now   func() time.Time
	// Random is where salts, nonces and tokens come from (crypto/rand; a
	// test may set its own).
	Random io.Reader
	// Reader answers a view's reads (reads.go); nil: none can be read.
	// Home is this machine's home folder, written "~" in what a view gets.
	// Both are set before the first request.
	Reader Reader
	Home   string

	mu sync.Mutex
	// What follows is kept in memory only, so a restart ends every view
	// (sessions.go). tries is the store's attempts, read once (nil: not
	// read yet, or they couldn't be).
	tries      *viewpass.Tries
	challenges map[string]*challenge
	sessions   map[string]*session // by viewing machine: one view each
	ended      map[string]string   // why a machine's last view ended
	lockNoted  throttle.Every      // audit lines for a locked-out machine's tries
	// storeSaid is what the store last said was wrong with each file ("":
	// nothing), so a file that stays unreadable is logged once, not at
	// every hello.
	storeSaid map[string]string
}

// NewService is the service over store, writing to log, on the clock now.
func NewService(store viewstore.Store, log audit.Audit, now func() time.Time) *Service {
	// The wall clock only. A time from time.Now also carries a monotonic
	// reading, which stops while the computer sleeps: a view's idle time
	// and longest life, and a lock, would not count the sleep.
	wall := func() time.Time { return now().Round(0) }
	return &Service{store: store, log: log, now: wall, Random: rand.Reader, storeSaid: map[string]string{},
		challenges: map[string]*challenge{}, sessions: map[string]*session{}, ended: map[string]string{},
		lockNoted: throttle.Every{Period: time.Minute, Max: 64}}
}

// Status says whether this machine can be viewed.
type Status struct {
	Set   bool      `json:"set"`
	Since time.Time `json:"since,omitzero"` // when the password was set
	// Reset and ResetBy: the password was set by a reset, without the one
	// before it, less than viewpass.ResetWarning ago (absent: it wasn't).
	Reset   time.Time `json:"reset,omitzero"`
	ResetBy string    `json:"resetBy,omitempty"`
	// First and FirstBy: a password was set while none was, which turned
	// viewing on, less than viewpass.ResetWarning ago. Both marks are kept
	// with the counts, not with the password: they are said also while no
	// password is set, and a clear and a new first password take neither
	// away.
	First   time.Time `json:"first,omitzero"`
	FirstBy string    `json:"firstBy,omitempty"`
}

// Status is whether a view password is set, and since when. A verifier
// that can't be read is none: viewing is off.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.verifier()
	st := Status{Set: ok, Since: v.Set}
	if t, ok := s.attempts(); ok {
		m := t.Marks.Fresh(s.now())
		st.Reset, st.ResetBy, st.First, st.FirstBy = m.Reset, m.ResetBy, m.First, m.FirstBy
	}
	return st
}

// mark notes that a password was set without proving the one before it:
// by a reset, or as the first one (s.mu held). It is kept with the counts,
// where a clear doesn't reach it. When they can't be read nothing is
// written over them, and the owner is told about that instead.
func (s *Service) mark(now time.Time, by string, reset bool) {
	t, ok := s.attempts()
	if !ok {
		return
	}
	if reset {
		t.Marks.Reset, t.Marks.ResetBy = now, by
	} else {
		t.Marks.First, t.Marks.FirstBy = now, by
	}
	s.saveAttempts()
}

// verifier is the kept verifier (s.mu held). The file is read every time:
// it is small, and a password set by another agentctl is seen at once. One
// that can't be read is none, so viewing is off, and the file is left as
// it is: when it reads again, viewing is on again with the same password.
func (s *Service) verifier() (viewpass.Verifier, bool) {
	v, ok, err := s.store.Verifier()
	s.storeNote("view password", err, "viewing is off until it can be read; the file is left as it is")
	return v, ok
}

// storeNote logs what the store said about one of its files, once: again
// only when it says something else, or when the file reads again (s.mu
// held).
func (s *Service) storeNote(what string, err error, then string) {
	said := ""
	if err != nil {
		said = err.Error()
	}
	if s.storeSaid[what] == said {
		return
	}
	s.storeSaid[what] = said
	if err != nil {
		log.Printf("%s: %v: %s", what, err, then)
		return
	}
	log.Printf("%s: its file reads again", what)
}

// The refusals of a change.
var (
	// ErrCurrent: a view password is set, and the call didn't come with it.
	ErrCurrent = errors.New("that isn't the current view password: changing it or turning viewing off needs the current one")
	// ErrUnreadable: the kept password can't be read, so nothing can be
	// checked against it. Only a reset replaces it.
	ErrUnreadable = errors.New("the kept view password can't be read, so the current one can't be checked: reset it (agentctl machines view-password reset)")
)

// SetPassword sets this machine's first view password, for by (this
// computer: "local" or "web"). With one set already it is ErrCurrent:
// ChangePassword takes the current one. The password is not kept: only
// its verifier.
func (s *Service) SetPassword(by, password string) error {
	return s.setPassword(by, "", password, false)
}

// ChangePassword replaces the view password with password, for by. It
// needs the current one (ErrCurrent); with none set it is SetPassword.
// Every view ends. No lock is lifted: the wrong passwords counted stay
// counted, and only time takes them back (viewpass.HalfLife).
func (s *Service) ChangePassword(by, current, password string) error {
	return s.setPassword(by, current, password, false)
}

// ResetPassword replaces the view password without the current one, for
// an owner who forgot it. It ends every view and lifts no lock, it has its
// own line in the audit log, and Status says so for viewpass.ResetWarning,
// whatever is done to the password after
// (agentctl doctor and the dashboard show it).
func (s *Service) ResetPassword(by, password string) error {
	return s.setPassword(by, "", password, true)
}

func (s *Service) setPassword(by, current, password string, reset bool) error {
	if err := viewpass.CheckPassword(password); err != nil {
		return err
	}
	salt := make([]byte, viewpass.SaltBytes)
	if _, err := io.ReadFull(s.Random, salt); err != nil {
		return err
	}
	now := s.now().UTC()
	// The slow hashes run before the lock is taken: the new verifier, and
	// the check of current.
	v, err := viewpass.NewVerifier(password, salt, now)
	if err != nil {
		return err
	}
	action := "view-password set"
	if reset {
		action = "view-password reset"
	}
	old, err := s.allowed(by, action, current, reset)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !reset && !s.same(old) {
		return ErrCurrent // it changed while the hashes ran
	}
	if err := s.store.SaveVerifier(v); err != nil {
		return err
	}
	s.passwordChanged()
	detail := ""
	switch {
	case reset:
		detail = "without the current password; every view ended, no lock lifted"
		s.mark(now, by, true)
	case old.StoredKey == nil:
		// The first password asks for nothing either: it turns viewing on.
		detail = "the first password: viewing is on"
		s.mark(now, by, false)
	}
	s.audit(by, action, 200, detail)
	return nil
}

// ClearPassword turns viewing off, for by. It needs the current password
// (ErrCurrent). With none set it does nothing.
func (s *Service) ClearPassword(by, current string) error {
	old, err := s.allowed(by, "view-password clear", current, false)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.same(old) {
		return ErrCurrent
	}
	if err := s.store.ClearVerifier(); err != nil {
		return err
	}
	s.passwordChanged()
	s.audit(by, "view-password clear", 200, "")
	return nil
}

// passwordChanged is what follows a new, cleared or reset password (s.mu
// held): every view ends and every check under way is dropped. No lock is
// lifted: the wrong passwords counted stay counted.
func (s *Service) passwordChanged() {
	for _, sess := range s.sessions {
		s.end(sess, viewpass.EndedPassword)
	}
	clear(s.challenges)
}

// allowed says whether by may replace or clear the kept password with
// current, and gives the verifier it checked against (the zero one: none
// is set). A reset asks nothing. A refusal is in the audit log.
func (s *Service) allowed(by, action, current string, reset bool) (viewpass.Verifier, error) {
	s.mu.Lock()
	old, set, err := s.store.Verifier()
	s.mu.Unlock()
	switch {
	case reset:
		return viewpass.Verifier{}, nil
	case err != nil:
		s.audit(by, action, 409, "refused: the kept password can't be read")
		return viewpass.Verifier{}, ErrUnreadable
	case !set:
		return viewpass.Verifier{}, nil
	case !old.Matches(current):
		s.audit(by, action, 403, "refused: not the current password")
		return viewpass.Verifier{}, ErrCurrent
	}
	return old, nil
}

// same says whether the kept verifier is still old (s.mu held).
func (s *Service) same(old viewpass.Verifier) bool {
	cur, set, err := s.store.Verifier()
	if err != nil {
		return false
	}
	if !set {
		return old.StoredKey == nil
	}
	return bytes.Equal(cur.StoredKey, old.StoredKey) && bytes.Equal(cur.Salt, old.Salt)
}

// audit writes one line. Nothing secret is ever in one: no password, proof,
// nonce, salt or token.
func (s *Service) audit(who, action string, status int, detail string) {
	if s.log != nil {
		s.log.Log(devices.AuditEntry{Device: who, Action: action, Status: status, Detail: detail})
	}
}
