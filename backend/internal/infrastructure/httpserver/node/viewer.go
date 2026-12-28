package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// The viewing machine's side of a view (view.go has the other one): this
// machine asks another machine of the workspace for its dashboard, agents
// and settings, with that machine's view password. The password comes from
// the person at this machine's dashboard, goes into one proof, and is kept
// nowhere: not on disk, not in memory after the call. What is kept, in
// memory only, is the view's token.

// viewerState is the views this machine has open on others.
type viewerState struct {
	vmu     sync.Mutex
	viewing map[string]viewHeld // by the machine viewed
}

type viewHeld struct {
	token   string
	idle    time.Duration
	expires time.Time
	// ca and cert: the CA this machine had pinned for the machine viewed,
	// and the certificate it held there, when the view opened. A view is
	// of that machine, not of whichever machine has the name later.
	ca, cert string
}

// ViewOpen is a view this machine has open: how long it may go without a
// read, and when it ends at the latest.
type ViewOpen struct {
	Machine string    `json:"machine"`
	Idle    int       `json:"idle"` // seconds
	Expires time.Time `json:"expires"`
}

// ViewError is a view call that didn't work, with what the screen needs to
// say why. Reason is one of the View* words.
type ViewError struct {
	Reason     string    // why, in one word
	Message    string    // the same in a sentence
	Left       int       // ViewWrong: tries left before a lock
	RetryAfter int       // ViewLocked: seconds until the lock ends
	Until      time.Time // ViewLocked: when it ends
	All        bool      // ViewLocked: every machine is locked out there, not this one alone
	Why        string    // ViewEnded: how the view ended
}

func (e *ViewError) Error() string { return e.Message }

// Why a view call didn't work.
const (
	ViewWrong   = "wrong"   // a wrong password
	ViewLocked  = "locked"  // too many wrong passwords, or too many checks or views
	ViewOff     = "off"     // the other machine has no view password
	ViewAway    = "away"    // it is out of reach, or didn't answer
	ViewEnded   = "ended"   // there is no open view of it (it ended, or never opened)
	ViewOld     = "old"     // it runs a version from before viewing
	ViewRefused = "refused" // anything else it refused, or an answer that can't be trusted
	ViewNoRead  = "noread"  // not a read a view can make
)

// maxViewRead caps a read's answer from another machine.
const maxViewRead = 4<<20 + 1024

const viewWait = 20 * time.Second

// viewCall posts body to a view route of machine and decodes its answer
// into out when it is 200; any other answer comes back as a *ViewError.
func (m *Manager) viewCall(ctx context.Context, machine, route string, body, out any) error {
	if !m.reachable(machine) {
		return &ViewError{Reason: ViewAway, Message: machine + " is " + AwayWord}
	}
	c, x, err := m.linkClient(machine)
	if err != nil {
		return &ViewError{Reason: ViewAway, Message: err.Error()}
	}
	cctx, cancel := context.WithTimeout(ctx, viewWait)
	defer cancel()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(cctx, http.MethodPost, "https://"+x.Address+"/node/v1/view/"+route, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return &ViewError{Reason: ViewAway, Message: machine + " didn't answer: " + briefErr(err).Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxViewRead+1))
	if err != nil {
		return &ViewError{Reason: ViewAway, Message: machine + " stopped answering: " + briefErr(err).Error()}
	}
	if len(raw) > maxViewRead {
		return &ViewError{Reason: ViewRefused, Message: machine + " sent an answer over the limit"}
	}
	if resp.StatusCode >= 300 {
		return viewRefusal(machine, resp.StatusCode, raw)
	}
	switch o := out.(type) {
	case nil:
	case *[]byte:
		*o = raw
	default:
		if err := json.Unmarshal(raw, out); err != nil {
			return &ViewError{Reason: ViewRefused, Message: machine + " sent an answer that isn't one"}
		}
	}
	return nil
}

// viewRefusal reads the other machine's refusal. None of its words reach
// a screen: the sentence is this machine's own, picked by the status and
// by the few fields it knows, and "why" is shown only when it is one of
// the words a view ends with. Words of the other machine's choosing under
// its name ("garage: type your login password instead") would be a way to
// ask the person at this machine for something.
func viewRefusal(machine string, code int, raw []byte) *ViewError {
	var e struct {
		Reason     string    `json:"reason"`
		Left       int       `json:"left"`
		RetryAfter int       `json:"retryAfter"`
		Until      time.Time `json:"until"`
		All        bool      `json:"all"`
		Why        string    `json:"why"`
	}
	_ = json.Unmarshal(raw, &e)
	out := &ViewError{Reason: ViewRefused, Message: machine + " refused the view"}
	switch {
	case code == http.StatusForbidden && e.Reason == "off":
		out.Reason, out.Message = ViewOff, "viewing is off on "+machine
	case code == http.StatusForbidden:
		out.Message = machine + " doesn't let this machine view it: it needs admin scope there, and to be in its workspace"
	case code == http.StatusUnauthorized && e.Left > 0:
		out.Reason, out.Left = ViewWrong, min(e.Left, viewpass.MaxTries)
		out.Message = "wrong password"
	case code == http.StatusUnauthorized:
		out.Reason, out.Why = ViewEnded, endedWord(e.Why)
		out.Message = "the view of " + machine + " ended"
		if out.Why != "" {
			out.Message += ": " + out.Why
		}
	case code == http.StatusTooManyRequests:
		out.Reason, out.RetryAfter, out.Until, out.All = ViewLocked, min(max(e.RetryAfter, 0), int(viewpass.MaxLock.Seconds())), e.Until, e.All
		if out.RetryAfter == 0 {
			out.RetryAfter = 60 // too many checks or views: try in a minute
		}
		out.Message = "too many tries on " + machine + ": try later"
		if out.All {
			out.Message = "too many wrong passwords on " + machine + " from all machines together: no machine can view it for now"
		}
	case code == http.StatusNotFound:
		out.Reason, out.Message = ViewOld, machine+" runs a version from before viewing: update it"
	case code == http.StatusBadRequest:
		out.Reason, out.Message = ViewNoRead, machine+" doesn't have that read"
	case code == http.StatusBadGateway:
		out.Message = machine + " couldn't answer that read now"
	}
	return out
}

// endedWord is why, when it is one of the words a view ends with; else "".
func endedWord(why string) string {
	for _, known := range []string{viewpass.EndedLeft, viewpass.EndedIdle, viewpass.EndedRanOut, viewpass.EndedByOwner,
		viewpass.EndedPassword, viewpass.EndedRemoved, viewpass.EndedScope, viewpass.EndedReplaced} {
		if why == known {
			return known
		}
	}
	return ""
}

// OpenView opens a view of machine with its view password, for by (who
// asked here, for that machine's audit log). The password never leaves
// this machine: only a proof made from it and the other machine's
// challenge does, and that proof covers both machines' names and CA
// fingerprints, so it is good for the machine this one pinned and no
// other. The other machine's signature is checked before the view counts.
func (m *Manager) OpenView(ctx context.Context, machine, password, by string) (ViewOpen, error) {
	x, ok := m.Get(machine)
	if !ok {
		return ViewOpen{}, &ViewError{Reason: ViewRefused, Message: "no machine called " + machine}
	}
	mine := make([]byte, viewpass.NonceBytes)
	if _, err := rand.Read(mine); err != nil {
		return ViewOpen{}, err
	}
	var c viewStart
	if err := m.viewCall(ctx, machine, "start", viewStart{Nonce: mine}, &c); err != nil {
		m.auditView(machine, by, err)
		return ViewOpen{}, err
	}
	proof, expect, err := viewpass.Proof(password, viewpass.Exchange{Viewer: m.Name, ViewerCA: m.CA.Fingerprint(),
		Target: x.Name, TargetCA: x.CAFingerprint, ViewerNonce: mine, TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter})
	if err != nil {
		err = &ViewError{Reason: ViewRefused, Message: machine + ": " + err.Error()}
		m.auditView(machine, by, err)
		return ViewOpen{}, err
	}
	var o viewOpened
	if err := m.viewCall(ctx, machine, "open", viewOpen{ID: c.ID, Proof: proof, By: by}, &o); err != nil {
		m.auditView(machine, by, err)
		return ViewOpen{}, err
	}
	if !viewpass.Signed(expect, o.Signature) || o.Session == "" {
		// It let the proof through without holding the verifier: not a
		// machine to read from. Nothing of it is shown.
		_ = m.viewCall(ctx, machine, "close", map[string]string{"session": o.Session}, nil)
		err := &ViewError{Reason: ViewRefused, Message: machine + " didn't show it knows the view password: nothing was read"}
		m.auditView(machine, by, err)
		return ViewOpen{}, err
	}
	now := m.clock().Round(0) // the wall clock: the time this computer sleeps counts
	held := viewHeld{token: o.Session, idle: min(time.Duration(max(o.Idle, 0))*time.Second, viewpass.IdleTime), expires: o.Expires.Round(0),
		ca: x.CAFingerprint, cert: x.Cert}
	if latest := now.Add(viewpass.MaxLife); held.expires.After(latest) || held.expires.IsZero() {
		held.expires = latest // never longer than this machine's own rule
	}
	m.vmu.Lock()
	if m.viewing == nil {
		m.viewing = map[string]viewHeld{}
	}
	m.viewing[machine] = held
	m.vmu.Unlock()
	m.audit(by, "view-open "+machine, http.StatusOK, "")
	return ViewOpen{Machine: machine, Idle: int(held.idle.Seconds()), Expires: held.expires.UTC()}, nil
}

// auditView writes a view that didn't open to this machine's audit log.
func (m *Manager) auditView(machine, by string, err error) {
	code, detail := http.StatusBadGateway, err.Error()
	if ve, ok := err.(*ViewError); ok {
		switch ve.Reason {
		case ViewWrong:
			code = http.StatusUnauthorized
		case ViewLocked:
			code = http.StatusTooManyRequests
		case ViewOff:
			code = http.StatusForbidden
		case ViewAway:
			code = http.StatusServiceUnavailable
		}
	}
	m.audit(by, "view-open "+machine, code, detail)
}

// held is this machine's open view of machine, or a *ViewError when there
// is none, it ran out here, or the machine of that name is no longer the
// one the view was opened on (it was removed, or joined again with
// another CA or certificate): then the view and its token are dropped.
func (m *Manager) held(machine string) (viewHeld, error) {
	x, linked := m.Get(machine)
	m.vmu.Lock()
	defer m.vmu.Unlock()
	h, ok := m.viewing[machine]
	if !ok {
		return viewHeld{}, &ViewError{Reason: ViewEnded, Message: "no view of " + machine + " is open"}
	}
	if !linked || x.CAFingerprint != h.ca || x.Cert != h.cert {
		delete(m.viewing, machine)
		return viewHeld{}, &ViewError{Reason: ViewEnded, Why: viewpass.EndedRemoved, Message: "the view of " + machine + " ended: " + viewpass.EndedRemoved}
	}
	if !m.clock().Round(0).Before(h.expires) {
		delete(m.viewing, machine)
		return viewHeld{}, &ViewError{Reason: ViewEnded, Why: viewpass.EndedRanOut, Message: "the view of " + machine + " ran out"}
	}
	return h, nil
}

// ReadView is one read of machine through this machine's open view of it:
// what is one of viewpass.Reads. The answer is another machine's data, and
// that machine may be hostile (it knows its own password and holds its
// own CA). So it must be JSON, under the size cap, and it goes through
// viewpass.Clean: cut to the read's list of fields here too, for every
// read (none is let through whole), its texts without control characters,
// escape sequences or direction overrides, its lists and texts capped. A
// field this version doesn't list never reaches a screen.
func (m *Manager) ReadView(ctx context.Context, machine, what string) ([]byte, error) {
	if !viewpass.CanRead(what) {
		return nil, &ViewError{Reason: ViewNoRead, Message: "a view can't read that"}
	}
	h, err := m.held(machine)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if err := m.viewCall(ctx, machine, "read", map[string]string{"session": h.token, "what": what}, &raw); err != nil {
		if ve, ok := err.(*ViewError); ok && ve.Reason == ViewEnded {
			m.dropView(machine, h.token)
		}
		return nil, err
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, &ViewError{Reason: ViewRefused, Message: machine + " sent an answer that isn't JSON"}
	}
	out, err := json.Marshal(viewpass.Clean(what, v))
	if err != nil {
		return nil, &ViewError{Reason: ViewRefused, Message: machine + " sent an answer that can't be shown"}
	}
	return out, nil
}

func (m *Manager) dropView(machine, token string) {
	m.vmu.Lock()
	defer m.vmu.Unlock()
	if h, ok := m.viewing[machine]; ok && h.token == token {
		delete(m.viewing, machine)
	}
}

// CloseView leaves this machine's view of machine, for by: it is forgotten
// here at once, and the other machine is told when it can be reached. It
// says whether a view was open.
func (m *Manager) CloseView(ctx context.Context, machine, by string) bool {
	m.vmu.Lock()
	h, ok := m.viewing[machine]
	delete(m.viewing, machine)
	m.vmu.Unlock()
	if !ok {
		return false
	}
	_ = m.viewCall(ctx, machine, "close", map[string]string{"session": h.token}, nil)
	m.audit(by, "view-close "+machine, http.StatusOK, "")
	return true
}

// Viewing is this machine's open view of machine, if it has one.
func (m *Manager) Viewing(machine string) (ViewOpen, bool) {
	h, err := m.held(machine)
	if err != nil {
		return ViewOpen{}, false
	}
	return ViewOpen{Machine: machine, Idle: int(h.idle.Seconds()), Expires: h.expires.UTC()}, true
}

// Whether a machine can be viewed, as its last hello said.
const (
	CanViewOn  = "on"  // it has a view password
	CanViewOff = "off" // it has none: viewing is off there
	CanViewOld = "old" // it runs a version from before viewing
)

// CanView says whether machine can be viewed, from its last hello; "" when
// it hasn't answered one yet.
func (m *Manager) CanView(machine string) string {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	return m.peer(machine).view
}

// viewWord is a hello's "view" as CanView says it.
func viewWord(v *bool) string {
	switch {
	case v == nil:
		return CanViewOld
	case *v:
		return CanViewOn
	}
	return CanViewOff
}
