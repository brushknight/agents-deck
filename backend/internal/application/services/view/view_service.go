// Package view is the service for viewing a machine from another machine
// of its workspace: the view password this machine's owner sets, and what
// follows from it. A machine without a view password can't be viewed.
//
// The password is an extra gate on top of the machines' link (TLS 1.3 and a
// device certificate): the service is asked only for a machine the link
// already let in. Setting and clearing the password is for this computer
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

	mu sync.Mutex
	// storeSaid is what the store last said was wrong with each file ("":
	// nothing), so a file that stays unreadable is logged once, not at
	// every hello.
	storeSaid map[string]string
}

// NewService is the service over store, writing to log, on the clock now.
func NewService(store viewstore.Store, log audit.Audit, now func() time.Time) *Service {
	return &Service{store: store, log: log, now: now, Random: rand.Reader, storeSaid: map[string]string{}}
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

// SetPassword sets or changes this machine's view password, for by (this
// computer: "local" or "web"). The password is not kept: only its
// verifier. A new password lifts no lock: the wrong passwords counted stay
// counted (only time takes them back, viewpass.HalfLife).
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
	s.audit(by, "view-password clear", 200, "")
	return nil
}

// audit writes one line. Nothing secret is ever in one: no password, proof,
// nonce, salt or token.
func (s *Service) audit(who, action string, status int, detail string) {
	if s.log != nil {
		s.log.Log(devices.AuditEntry{Device: who, Action: action, Status: status, Detail: detail})
	}
}
