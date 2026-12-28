package node

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	viewsvc "github.com/brushknight/agents-deck/backend/internal/application/services/view"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// Viewing another machine (docs/protocol.md, "Viewing another machine"):
// a machine of the workspace shows this machine's dashboard, agents and
// settings, as this machine sees them. The link's TLS and certificate come
// first, as for every /node/v1 call; then this machine's view password,
// which its owner set here, is checked on top. Without one, nothing can be
// viewed.
//
// The password never crosses the link. The viewing machine starts a check
// (view/start), makes a proof from the password and this machine's
// challenge (domain/viewpass), and opens a view with it (view/open). The
// proof covers both machines' names and CA fingerprints, so it checks
// nowhere else. The view is a token, kept in memory on both sides, for
// that machine's certificate alone.

// viewState is this machine's part in viewing: the service that keeps its
// view password and its open views (services/view). nil: this machine
// can't be viewed, and has no view password to set.
type viewState struct {
	Views *viewsvc.Service
}

// viewRefusalWait slows every refused check, like the other refusals on
// /node/v1.
const viewRefusalWait = 300 * time.Millisecond

// viewer is the machine a view call came from, looked up again by its
// certificate as a read of results is (ServeResults): its name, the CA
// this machine pinned for it, and its certificate's serial. A machine that
// is no longer in the workspace, or holds another certificate now, loses
// its view and gets 403.
func (m *Manager) viewer(w http.ResponseWriter, from devices.Device) (viewsvc.Self, viewsvc.Viewer, bool) {
	if m.Views == nil {
		writeErr(w, http.StatusForbidden, m.Name+" can't be viewed")
		return viewsvc.Self{}, viewsvc.Viewer{}, false
	}
	gone := func() (viewsvc.Self, viewsvc.Viewer, bool) {
		m.Views.Drop(from.Name, viewpass.EndedRemoved)
		writeErr(w, http.StatusForbidden, m.Name+" no longer has "+from.Name+" in its workspace, or not with this certificate")
		return viewsvc.Self{}, viewsvc.Viewer{}, false
	}
	if m.Devices != nil {
		d, ok := m.Devices.ByCertSerial(from.CertSerial)
		if !ok || d.Kind != devices.Node || d.Name != from.Name {
			return gone()
		}
	}
	x, ok := m.Get(from.Name)
	if !ok || x.CAFingerprint == "" {
		return gone()
	}
	return viewsvc.Self{Name: m.Name, CA: m.CA.Fingerprint()},
		viewsvc.Viewer{Name: from.Name, CA: x.CAFingerprint, Serial: from.CertSerial}, true
}

// viewRefused answers a view call the service refused, with its status and
// what the viewing machine needs to say why: the tries left, the seconds
// until a lock ends, or why the view ended.
func (m *Manager) viewRefused(w http.ResponseWriter, err error) {
	body := map[string]any{"error": err.Error()}
	code := http.StatusInternalServerError
	var wrong *viewsvc.WrongError
	var locked *viewsvc.LockedError
	var ended *viewsvc.EndedError
	switch {
	case errors.Is(err, viewsvc.ErrOff):
		code = http.StatusForbidden
		body["error"] = "viewing is off on " + m.Name
		body["reason"] = "off"
	case errors.Is(err, viewsvc.ErrBadStart):
		code = http.StatusBadRequest
	case errors.Is(err, viewsvc.ErrChallenge):
		code = http.StatusGone
	case errors.Is(err, viewsvc.ErrBusy), errors.Is(err, viewsvc.ErrFull):
		code = http.StatusTooManyRequests
	case errors.As(err, &wrong):
		code = http.StatusUnauthorized
		body["left"] = wrong.Left
	case errors.As(err, &locked):
		code = http.StatusTooManyRequests
		body["retryAfter"] = max(int(locked.Until.Sub(m.clock()).Seconds()), 1)
		body["until"] = locked.Until.UTC()
	case errors.As(err, &ended):
		code = http.StatusUnauthorized
		body["why"] = ended.Why
	}
	if code == http.StatusUnauthorized || code == http.StatusTooManyRequests {
		time.Sleep(viewRefusalWait)
	}
	writeJSON(w, code, body)
}

// viewStart is POST /node/v1/view/start, both ways.
type viewStart struct {
	Nonce []byte `json:"nonce"` // the viewing machine's, then this machine's in the answer
	ID    string `json:"id,omitempty"`
	Salt  []byte `json:"salt,omitempty"`
	Iter  int    `json:"iter,omitempty"`
}

// ServeViewStart: POST /node/v1/view/start from a node: the first step of
// checking the view password. It answers this machine's salt, round count
// and nonce; nothing is counted.
func (m *Manager) ServeViewStart(w http.ResponseWriter, r *http.Request, from devices.Device) {
	self, v, ok := m.viewer(w, from)
	if !ok {
		return
	}
	var b viewStart
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	c, err := m.Views.Start(self, v, b.Nonce)
	if err != nil {
		m.viewRefused(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewStart{ID: c.ID, Salt: c.Salt, Iter: c.Iter, Nonce: c.Nonce})
}

// viewOpen is the body of POST /node/v1/view/open, and viewOpened its
// answer.
type viewOpen struct {
	ID    string `json:"id"`
	Proof []byte `json:"proof"`
	By    string `json:"by"` // who asked on the viewing machine
}

type viewOpened struct {
	Session   string    `json:"session"`
	Idle      int       `json:"idle"` // seconds a view may go without a read
	Expires   time.Time `json:"expires"`
	Signature []byte    `json:"signature"`
}

// ServeViewOpen: POST /node/v1/view/open from a node: the proof for a
// started check. A right one opens a view.
func (m *Manager) ServeViewOpen(w http.ResponseWriter, r *http.Request, from devices.Device) {
	_, v, ok := m.viewer(w, from)
	if !ok {
		return
	}
	var b viewOpen
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.ID == "" {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	o, err := m.Views.Open(v, b.ID, b.Proof, b.By)
	if err != nil {
		m.viewRefused(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOpened{Session: o.Token, Idle: int(o.Idle.Seconds()), Expires: o.Expires.UTC(), Signature: o.Signature})
}

// ServeViewClose: POST /node/v1/view/close from a node: the viewing
// machine leaves. 204 also for a view that is gone already.
func (m *Manager) ServeViewClose(w http.ResponseWriter, r *http.Request, from devices.Device) {
	_, v, ok := m.viewer(w, from)
	if !ok {
		return
	}
	var b struct{ Session string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	m.Views.Close(v, b.Session)
	w.WriteHeader(http.StatusNoContent)
}

// ServeViewRead: POST /node/v1/view/read from a node: one read of this
// machine for the calling machine's open view. The read is a name
// (viewpass.Reads), never a path. The answer is the read's JSON, with only
// the fields a view may have.
func (m *Manager) ServeViewRead(w http.ResponseWriter, r *http.Request, from devices.Device) {
	_, v, ok := m.viewer(w, from)
	if !ok {
		return
	}
	var b struct{ Session, What string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil || b.What == "" {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	body, err := m.Views.Read(r.Context(), v, b.Session, b.What)
	var unread *viewsvc.UnreadError
	switch {
	case errors.Is(err, viewsvc.ErrNoRead):
		writeErr(w, http.StatusBadRequest, "a view can't read "+strconv.Quote(clip(b.What, 40)))
	case errors.As(err, &unread):
		writeErr(w, http.StatusBadGateway, m.Name+": "+err.Error())
	case err != nil:
		m.viewRefused(w, err)
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

// clip is s, cut to n bytes.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Viewers are the machines viewing this one now and the ones locked out,
// for this machine's owner. A view of a machine that left the workspace,
// or holds another certificate now, ends first.
func (m *Manager) Viewers() ([]viewsvc.Session, []viewsvc.Lock) {
	if m.Views == nil {
		return []viewsvc.Session{}, []viewsvc.Lock{}
	}
	if m.Devices != nil {
		m.Views.Keep(func(v viewsvc.Viewer) bool {
			d, ok := m.Devices.ByCertSerial(v.Serial)
			return ok && d.Kind == devices.Node && d.Name == v.Name
		})
	}
	return m.Views.Sessions(), m.Views.Locks()
}

// viewable is the hello's "view": whether this machine has a view
// password, so the others can say "viewing is off" without asking.
func (m *Manager) viewable() *bool {
	on := m.Views != nil && m.Views.Status().Set
	return &on
}
