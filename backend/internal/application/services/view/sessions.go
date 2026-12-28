package view

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// Self is this machine, as the others know it.
type Self struct {
	Name string
	CA   string // its CA fingerprint
}

// Viewer is the machine that asks to view this one, as the link checked
// it: its name, the fingerprint of the CA this machine pinned for it, and
// the serial of the certificate it holds here.
type Viewer struct {
	Name   string
	CA     string
	Serial string
}

// Challenge is this machine's answer to a started check.
type Challenge struct {
	ID    string
	Salt  []byte
	Iter  int
	Nonce []byte
}

// Opened is a view that just opened: its token, how long it may sit idle,
// when it ends at the latest, and this machine's signature of the check.
type Opened struct {
	Token     string
	Idle      time.Duration
	Expires   time.Time
	Signature []byte
}

// Session is one open view, as this machine's owner sees it.
type Session struct {
	Viewer  string    `json:"viewer"`  // the viewing machine
	By      string    `json:"by"`      // who asked there
	Opened  time.Time `json:"opened"`  // when the password was checked
	Last    time.Time `json:"last"`    // its last read
	Expires time.Time `json:"expires"` // when it ends at the latest
}

// Lock is a viewing machine locked out after wrong passwords.
type Lock struct {
	Viewer string    `json:"viewer"`
	Until  time.Time `json:"until"`
}

// The refusals. A transport gives each its status.
var (
	// ErrOff: no view password is set here, so nothing can be viewed.
	ErrOff = errors.New("viewing is off: no view password is set")
	// ErrChallenge: the check named was never started by this machine, was
	// used, or ran out.
	ErrChallenge = errors.New("that check ran out or was used: start again")
	// ErrBusy: the viewing machine has too many checks under way.
	ErrBusy = errors.New("too many checks under way: wait a minute")
	// ErrFull: as many machines view this one as may.
	ErrFull = errors.New("too many machines are viewing this one")
	// ErrBadStart: a check was started without a nonce of the right size.
	ErrBadStart = errors.New("a check starts with a nonce")
)

// WrongError: the password was wrong; Left tries remain before a lock.
type WrongError struct{ Left int }

func (e *WrongError) Error() string {
	return fmt.Sprintf("wrong password, %s left", tries(e.Left))
}

func tries(n int) string {
	if n == 1 {
		return "1 try"
	}
	return fmt.Sprintf("%d tries", n)
}

// LockedError: the viewing machine is locked out until Until. All: so is
// every other machine, because of the wrong passwords of all machines
// together, or because the kept count can't be read.
type LockedError struct {
	Until time.Time
	All   bool
}

func (e *LockedError) Error() string {
	if e.All {
		return "too many wrong passwords from the workspace's machines together: viewing is locked for every machine until " + e.Until.UTC().Format(time.RFC3339)
	}
	return "too many wrong passwords: locked until " + e.Until.UTC().Format(time.RFC3339)
}

// EndedError: there is no such view. Why says how the machine's last one
// ended ("" when it never had one, or the token isn't its).
type EndedError struct{ Why string }

func (e *EndedError) Error() string {
	if e.Why == "" {
		return "no such view"
	}
	return "the view ended: " + e.Why
}

type challenge struct {
	self        Self
	viewer      Viewer
	viewerNonce []byte
	targetNonce []byte
	expires     time.Time
}

type session struct {
	viewer       Viewer
	by           string
	hash         [sha256.Size]byte // of the token
	opened, last time.Time
	read         map[string]bool // the reads it made, for the audit log
}

// attempts is the wrong passwords kept, read from the store once (s.mu
// held). ok is false while they can't be read: then every machine counts
// as locked out, the file is left as it is and never saved over, and the
// next call reads again. A count that started at zero because a file
// couldn't be read for a moment would be a lock that fails open.
func (s *Service) attempts() (t *viewpass.Tries, ok bool) {
	if s.tries == nil {
		kept, err := s.store.Attempts()
		s.storeNote("view attempts", err, "viewing is locked for every machine until it can be read; the file is left as it is")
		if err != nil {
			return nil, false
		}
		if kept.Machines == nil {
			kept.Machines = map[string]viewpass.Attempts{}
		}
		s.tries = &kept
	}
	return s.tries, true
}

// saveAttempts keeps the count. It is only called after attempts read it,
// so it never writes over a file that couldn't be read.
func (s *Service) saveAttempts() {
	if s.tries == nil {
		return
	}
	if err := s.store.SaveAttempts(*s.tries); err != nil {
		// The count stays in memory, so the lock holds until a restart.
		log.Printf("view password: the wrong tries couldn't be kept: %v", err)
	}
}

func (s *Service) random(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(s.Random, b); err != nil {
		return nil, err
	}
	return b, nil
}

// allMachines is the name the audit log and the throttle use for what
// concerns every viewing machine. No machine can be called that: a name
// has no space.
const allMachines = "all machines"

// locked says whether from is locked out now, and writes the refusal to
// the audit log, at most once a minute for one machine (s.mu held). Three
// things lock: the kept count can't be read (every machine, for as long
// as that lasts), the wrong passwords of all machines together (every
// machine), and from's own.
func (s *Service) locked(from Viewer, now time.Time) error {
	t, ok := s.attempts()
	if !ok {
		if s.lockNoted.Allow(allMachines, now) {
			s.audit(from.Name, "view-open", 429, "locked: the count of wrong passwords can't be read")
		}
		return &LockedError{Until: now.Add(viewpass.MaxLock), All: true}
	}
	if until, locked := t.All.Locked(now); locked {
		if s.lockNoted.Allow(allMachines, now) {
			s.audit(from.Name, "view-open", 429, "locked for every machine until "+until.UTC().Format(time.RFC3339))
		}
		return &LockedError{Until: until, All: true}
	}
	until, locked := t.Machines[from.Name].Locked(now)
	if !locked {
		return nil
	}
	if s.lockNoted.Allow(from.Name, now) {
		s.audit(from.Name, "view-open", 429, "locked until "+until.UTC().Format(time.RFC3339))
	}
	return &LockedError{Until: until}
}

// Start begins a check of the view password for from: this machine's
// salt, round count and nonce, to make the proof with. It counts nothing.
// ErrOff when no password is set, *LockedError while from is locked out.
func (s *Service) Start(self Self, from Viewer, nonce []byte) (Challenge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	v, ok := s.verifier()
	if !ok {
		return Challenge{}, ErrOff
	}
	if err := s.locked(from, now); err != nil {
		return Challenge{}, err
	}
	if len(nonce) < viewpass.NonceBytes || len(nonce) > 4*viewpass.NonceBytes {
		return Challenge{}, ErrBadStart
	}
	open := 0
	for id, c := range s.challenges {
		switch {
		case !now.Before(c.expires):
			delete(s.challenges, id)
		case c.viewer.Name == from.Name:
			open++
		}
	}
	if open >= viewpass.MaxChallenges {
		return Challenge{}, ErrBusy
	}
	id, err := s.random(16)
	if err != nil {
		return Challenge{}, err
	}
	mine, err := s.random(viewpass.NonceBytes)
	if err != nil {
		return Challenge{}, err
	}
	c := &challenge{self: self, viewer: from, viewerNonce: append([]byte(nil), nonce...), targetNonce: mine,
		expires: now.Add(viewpass.ChallengeTTL)}
	s.challenges[hex.EncodeToString(id)] = c
	return Challenge{ID: hex.EncodeToString(id), Salt: v.Salt, Iter: v.Iter, Nonce: mine}, nil
}

// Open checks from's proof for the check id, asked there by by. A right
// one opens a view; a wrong one is counted, and the MaxTries-th locks from
// out (*WrongError, *LockedError). A check works once, for the machine and
// certificate that started it.
func (s *Service) Open(from Viewer, id string, proof []byte, by string) (Opened, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	who := asked(by, from.Name)
	if err := s.locked(from, now); err != nil {
		return Opened{}, err
	}
	c, ok := s.challenges[id]
	delete(s.challenges, id)
	if !ok || c.viewer != from || !now.Before(c.expires) {
		return Opened{}, ErrChallenge
	}
	v, ok := s.verifier()
	if !ok {
		return Opened{}, ErrOff
	}
	sig, ok := v.Check(proof, viewpass.Exchange{Viewer: from.Name, ViewerCA: from.CA, Target: c.self.Name, TargetCA: c.self.CA,
		ViewerNonce: c.viewerNonce, TargetNonce: c.targetNonce, Salt: v.Salt, Iter: v.Iter})
	if !ok {
		// locked read the count a moment ago, under this lock: it is there.
		a, locked := s.tries.Machines[from.Name].Failed(now)
		s.tries.Machines[from.Name] = a
		hour := s.tries.All.Count(now) + 1 // with this one, before a lock starts the count again
		all, allLocked := s.tries.All.Failed(now)
		s.tries.All = all
		s.saveAttempts()
		detail := fmt.Sprintf("wrong password, %s left, asked by %s", tries(a.Left()), who)
		if locked {
			detail = "wrong password, asked by " + who
		}
		s.audit(from.Name, "view-open", 401, detail)
		if locked {
			s.audit(from.Name, "view-lock", 429, "locked until "+a.LockedUntil.UTC().Format(time.RFC3339))
			s.lockNoted.Allow(from.Name, now) // the lock's own line stands for the next minute's refusals
		}
		if allLocked {
			// Under the name that sent the last one, with the names behind
			// the others in the view-open lines above it.
			count := fmt.Sprintf("%d wrong passwords within %s", viewpass.TotalTries, viewpass.TotalWindow)
			if hour < viewpass.TotalTries {
				count = fmt.Sprintf("%d wrong passwords within %s", viewpass.DayTries, viewpass.DayWindow)
			}
			s.audit(from.Name, "view-lock-all", 429, count+" from all machines together: viewing is locked for every machine until "+all.LockedUntil.UTC().Format(time.RFC3339))
			s.lockNoted.Allow(allMachines, now)
			log.Printf("view password: %s from all machines together: viewing is locked for every machine until %s", count, all.LockedUntil.Local().Format("2 Jan 15:04"))
		}
		switch {
		case locked:
			return Opened{}, &LockedError{Until: a.LockedUntil}
		case allLocked:
			return Opened{}, &LockedError{Until: all.LockedUntil, All: true}
		}
		return Opened{}, &WrongError{Left: a.Left()}
	}
	// A right password takes no wrong one back: the count and the locks
	// in a row stay, and only time halves them (viewpass.HalfLife). Else
	// someone guessing with this machine's certificate between its owner's
	// own views would never be locked out.
	s.prune(now)
	if old, ok := s.sessions[from.Name]; ok {
		s.end(old, viewpass.EndedReplaced)
	}
	if len(s.sessions) >= viewpass.MaxSessions {
		s.audit(from.Name, "view-open", 429, "too many machines are viewing, asked by "+who)
		return Opened{}, ErrFull
	}
	token, err := s.random(32)
	if err != nil {
		return Opened{}, err
	}
	s.sessions[from.Name] = &session{viewer: from, by: who, hash: sha256.Sum256(token), opened: now, last: now, read: map[string]bool{}}
	delete(s.ended, from.Name)
	s.audit(from.Name, "view-open", 200, "asked by "+who)
	return Opened{Token: base64.RawURLEncoding.EncodeToString(token), Idle: viewpass.IdleTime,
		Expires: now.Add(viewpass.MaxLife), Signature: sig}, nil
}

// asked is who asked on the viewing machine, as the audit log names them:
// what that machine said, cut to a name's characters, at that machine.
func asked(by, machine string) string {
	var b strings.Builder
	for _, r := range by {
		if b.Len() >= 64 {
			break
		}
		if r > 0x20 && r < 0x7f && r != '"' && r != '\\' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		b.WriteString("someone")
	}
	return b.String() + "@" + machine
}

// check finds from's open view by its token and notes a read at now (s.mu
// held). A view past its idle time or its longest life ends here.
func (s *Service) check(from Viewer, token string, now time.Time) (*session, error) {
	sess, ok := s.sessions[from.Name]
	if !ok {
		return nil, &EndedError{Why: s.ended[from.Name]}
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	hash := sha256.Sum256(raw)
	if err != nil || sess.viewer != from || subtle.ConstantTimeCompare(hash[:], sess.hash[:]) != 1 {
		return nil, &EndedError{}
	}
	if why, ended := viewpass.Ended(sess.opened, sess.last, now); ended {
		s.end(sess, why)
		return nil, &EndedError{Why: why}
	}
	sess.last = now
	return sess, nil
}

// Check says whether token is from's open view, and counts as a read: the
// idle time starts again.
func (s *Service) Check(from Viewer, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.check(from, token, s.now())
	return err
}

// Close ends from's view, as the viewing machine asked. A view that is
// gone already is no error.
func (s *Service) Close(from Viewer, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, err := s.check(from, token, s.now()); err == nil {
		s.end(sess, viewpass.EndedLeft)
	}
}

// end closes sess because of why, with a line in the audit log (s.mu held).
func (s *Service) end(sess *session, why string) {
	if s.sessions[sess.viewer.Name] != sess {
		return
	}
	delete(s.sessions, sess.viewer.Name)
	s.ended[sess.viewer.Name] = why
	s.audit(sess.viewer.Name, "view-close", 200, why+", opened by "+sess.by)
}

// prune ends the views past their time (s.mu held).
func (s *Service) prune(now time.Time) {
	for _, sess := range s.sessions {
		if why, ended := viewpass.Ended(sess.opened, sess.last, now); ended {
			s.end(sess, why)
		}
	}
}

// Sessions are the open views, by viewing machine.
func (s *Service) Sessions() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(s.now())
	out := []Session{}
	for _, sess := range s.sessions {
		out = append(out, Session{Viewer: sess.viewer.Name, By: sess.by, Opened: sess.opened, Last: sess.last,
			Expires: sess.opened.Add(viewpass.MaxLife)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Viewer < out[j].Viewer })
	return out
}

// Locks are the viewing machines locked out now. Empty while the count
// can't be read (Guard says so).
func (s *Service) Locks() []Lock {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := []Lock{}
	t, ok := s.attempts()
	if !ok {
		return out
	}
	for name, a := range t.Machines {
		if until, locked := a.Locked(now); locked {
			out = append(out, Lock{Viewer: name, Until: until})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Viewer < out[j].Viewer })
	return out
}

// Guard is the count across all viewing machines, for this machine's
// owner.
type Guard struct {
	// LockedUntil: viewing is locked for every machine until then (zero:
	// it isn't).
	LockedUntil time.Time `json:"lockedUntil,omitzero"`
	// Wrong: the wrong passwords of the last viewpass.TotalWindow, from all
	// machines together; viewpass.TotalTries lock.
	Wrong int `json:"wrong"`
	// WrongDay: the same for the last viewpass.DayWindow;
	// viewpass.DayTries lock.
	WrongDay int `json:"wrongDay"`
	// Unreadable: the kept count can't be read, so every machine is locked
	// out for as long as that lasts ("": it reads).
	Unreadable string `json:"unreadable,omitempty"`
}

// Guard says how the count across all machines stands now.
func (s *Service) Guard() Guard {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	t, ok := s.attempts()
	if !ok {
		return Guard{Unreadable: s.storeSaid["view attempts"]}
	}
	g := Guard{Wrong: t.All.Count(now), WrongDay: t.All.CountDay(now)}
	if until, locked := t.All.Locked(now); locked {
		g.LockedUntil = until
	}
	return g
}

// End closes the view of the machine called name, or every view when name
// is "", for this machine's owner (by: "local" or "web"). It says how many
// it closed.
func (s *Service) End(by, name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sess := range s.sessions {
		if name == "" || sess.viewer.Name == name {
			s.end(sess, viewpass.EndedByOwner+" ("+by+")")
			s.ended[sess.viewer.Name] = viewpass.EndedByOwner
			n++
		}
	}
	return n
}

// Drop ends what the machine called name has here, because of why: its
// view and its checks under way. For a machine that was removed from the
// workspace, or whose certificate no longer counts.
func (s *Service) Drop(name, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[name]; ok {
		s.end(sess, why)
	}
	for id, c := range s.challenges {
		if c.viewer.Name == name {
			delete(s.challenges, id)
		}
	}
}

// Keep ends every view of a machine that valid no longer takes (removed,
// revoked, with another certificate or a lower scope now), because of the
// why valid gives.
func (s *Service) Keep(valid func(Viewer) (why string, ok bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.sessions {
		if why, ok := valid(sess.viewer); !ok {
			s.end(sess, why)
		}
	}
}
