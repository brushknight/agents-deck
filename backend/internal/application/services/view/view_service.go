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
package view

import (
	"crypto/rand"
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
	// (sessions.go). tries is the store's attempts, read once.
	tries      map[string]viewpass.Attempts
	challenges map[string]*challenge
	sessions   map[string]*session // by viewing machine: one view each
	ended      map[string]string   // why a machine's last view ended
	lockNoted  throttle.Every      // audit lines for a locked-out machine's tries
}

// NewService is the service over store, writing to log, on the clock now.
func NewService(store viewstore.Store, log audit.Audit, now func() time.Time) *Service {
	return &Service{store: store, log: log, now: now, Random: rand.Reader,
		challenges: map[string]*challenge{}, sessions: map[string]*session{}, ended: map[string]string{},
		lockNoted: throttle.Every{Period: time.Minute, Max: 64}}
}

// Status says whether this machine can be viewed.
type Status struct {
	Set   bool      `json:"set"`
	Since time.Time `json:"since,omitzero"` // when the password was set
}

// Status is whether a view password is set, and since when. A verifier
// that can't be read is none: viewing is off.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.verifier()
	return Status{Set: ok, Since: v.Set}
}

// verifier is the kept verifier (s.mu held). The file is read every time:
// it is small, and a password set by another agentctl is seen at once.
func (s *Service) verifier() (viewpass.Verifier, bool) {
	v, ok, err := s.store.Verifier()
	if err != nil {
		log.Printf("view password: %v: viewing is off", err)
	}
	return v, ok
}

// SetPassword sets or changes this machine's view password, for by (this
// computer: "local" or "web"). The password is not kept: only its
// verifier. A new password clears every lock.
func (s *Service) SetPassword(by, password string) error {
	if err := viewpass.CheckPassword(password); err != nil {
		return err
	}
	salt := make([]byte, viewpass.SaltBytes)
	if _, err := io.ReadFull(s.Random, salt); err != nil {
		return err
	}
	// The slow hash runs before the lock is taken.
	v, err := viewpass.NewVerifier(password, salt, s.now().UTC())
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SaveVerifier(v); err != nil {
		return err
	}
	s.passwordChanged()
	s.audit(by, "view-password set", 200, "")
	return nil
}

// ClearPassword turns viewing off, for by.
func (s *Service) ClearPassword(by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.ClearVerifier(); err != nil {
		return err
	}
	s.passwordChanged()
	s.audit(by, "view-password clear", 200, "")
	return nil
}

// passwordChanged is what follows a new or cleared password (s.mu held):
// every view ends, every check under way is dropped, and no machine stays
// locked out.
func (s *Service) passwordChanged() {
	for _, sess := range s.sessions {
		s.end(sess, viewpass.EndedPassword)
	}
	clear(s.challenges)
	s.tries = map[string]viewpass.Attempts{}
	if err := s.store.SaveAttempts(s.tries); err != nil {
		log.Printf("view password: the locks couldn't be cleared: %v", err)
	}
}

// audit writes one line. Nothing secret is ever in one: no password, proof,
// nonce, salt or token.
func (s *Service) audit(who, action string, status int, detail string) {
	if s.log != nil {
		s.log.Log(devices.AuditEntry{Device: who, Action: action, Status: status, Detail: detail})
	}
}
