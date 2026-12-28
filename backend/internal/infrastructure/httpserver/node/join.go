package node

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// Joining, step by step (A is a member, B joins):
//
//  1. B: GET  A/node/v1/ca            (no certificate) A's CA; B checks it against the code.
//  2. B: POST A/node/v1/join          (no certificate, pinned to A's CA) the code's secret,
//     B's name, a request for a certificate from A's CA, B's CA and port. A signs it, adds
//     B as a node, and answers with B's certificate and a request of its own.
//  3. B signs A's request with its CA, adds A as a node, keeps A in machines.json.
//  4. B: POST A/node/v1/join/finish   (B's new certificate) A's certificate from B's CA.
//     A keeps B in machines.json.

// DefaultPort is the device listener's port when an address has none.
const DefaultPort = "7341"

// caAnswer is GET /node/v1/ca.
type caAnswer struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	CA      string `json:"ca"`
}

type joinRequest struct {
	Code string `json:"code,omitempty"` // the code's secret
	// Or an introduction token (introduce.go), with the joining machine's
	// CA's signature over it, its name, CSR and CA.
	Token string `json:"token,omitempty"`
	Proof []byte `json:"proof,omitempty"`
	Name  string `json:"name"` // the joining machine
	CSR   string `json:"csr"`  // for a certificate from this machine's CA
	CA    string `json:"ca"`   // the joining machine's CA
	Port  string `json:"port"` // its device listener's port
}

type joinAnswer struct {
	Name string `json:"name"` // this machine
	Cert string `json:"cert"` // the joining machine's certificate here
	CSR  string `json:"csr"`  // for this machine's certificate there
}

// Hello is GET /node/v1/hello: who answers.
type Hello struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Fingerprint string `json:"fingerprint"` // its CA
	// Clock is its HLC when it answered, and Wall its wall clock then, in
	// Unix milliseconds (clock.go). Both absent from a machine from before
	// clocks (0.8.0 and older), which ignores them too.
	Clock clock.Timestamp `json:"clock,omitzero"`
	Wall  int64           `json:"wall,omitempty"`
	// Addresses is where it listens for other machines, "host:port" each
	// (addresses.go). Absent from a machine from before.
	Addresses []string `json:"addresses,omitempty"`
	// Started is when its service started, in Unix milliseconds: a new
	// value says it restarted (perhaps on another version), so what this
	// machine held back from it is tried again at once (feed.go). Absent
	// from older versions.
	Started int64 `json:"started,omitempty"`
	// View: whether it can be viewed (a view password is set there). Absent
	// from a machine from before viewing.
	View *bool `json:"view,omitempty"`
}

// ---- the member's side (served on the device listener only) -----------------------------------

// ServeCA: GET /node/v1/ca, without a certificate. The CA is public; the
// joining machine checks it against the code before it sends the code.
func (m *Manager) ServeCA(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, caAnswer{Name: m.Name, Version: m.Version, CA: string(m.CA.PEM)})
}

// ServeJoin: POST /node/v1/join, without a certificate (like POST /v1/pair).
func (m *Manager) ServeJoin(w http.ResponseWriter, r *http.Request) {
	var req joinRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	// Until the code or token checks out, nothing the caller sent is
	// trusted: its tries are limited by address, and what fails is audited
	// by address, counted, without its name (joinguard.go).
	src, ok := m.joinTry(joinSource(r))
	if !ok {
		m.joinRefused(src)
		w.Header().Set("Retry-After", m.joinWait(src))
		writeErr(w, http.StatusTooManyRequests, "too many joins from this address that didn't work: wait a minute and try again with a new code (agentctl machines invite)")
		return
	}
	by, origin := "", ""
	if req.hasToken() && m.isDisputed(req.Name) {
		m.joinFailed(src)
		writeErr(w, http.StatusConflict, errDisputed.Error())
		return
	}
	if req.hasToken() {
		var err error
		if by, origin, err = m.redeemToken(req); err != nil {
			time.Sleep(300 * time.Millisecond) // slow down guessing
			m.joinFailed(src)
			writeErr(w, http.StatusUnauthorized, err.Error())
			return
		}
	} else if !m.redeem(req.Code) {
		time.Sleep(300 * time.Millisecond) // slow down guessing
		m.joinFailed(src)
		writeErr(w, http.StatusUnauthorized, "the join code expired, was used already or is wrong: run `agentctl machines invite` again")
		return
	}
	m.joinWent(src)
	if err := devices.ValidName(req.Name); errors.Is(err, devices.ErrReservedName) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("machine name %q is kept for the deck itself: set another machineName in config.json (its projects' folders, links and map tiles move to the new name at the restart), restart and join again", req.Name))
		return
	} else if err != nil || req.Name == m.Name {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("machine name %q: it must differ from %q and be lowercase letters, digits and dashes", req.Name, m.Name))
		return
	}
	theirCA, err := parseCert([]byte(req.CA))
	if err != nil || !theirCA.IsCA {
		writeErr(w, http.StatusBadRequest, "the joining machine's CA isn't a CA certificate")
		return
	}
	// A machine linked here under that name with another CA keeps its
	// place: nothing is signed, and a token for the name is spent.
	if x, ok := m.Get(req.Name); ok && x.CAFingerprint != pki.Fingerprint(theirCA.Raw) {
		if by != "" {
			m.spendToken(req.Name)
		}
		m.audit(req.Name, "join", http.StatusConflict, "refused: a machine of that name is linked here with another CA")
		writeErr(w, http.StatusConflict, fmt.Sprintf("a machine called %q is linked with %s already, with another CA: remove it there first (agentctl machines remove %s)", req.Name, m.Name, req.Name))
		return
	}
	// applyRemovals waits while a join goes on: it would drop the new
	// device, for a removal that a fresh join's record (revive, or one an
	// introduction brought) has replaced meanwhile.
	m.removing.Lock()
	defer m.removing.Unlock()
	if by != "" && m.isHeld(req.Name) {
		// Held since the machine that introduced it was removed (held.go):
		// another introduction doesn't let it back, a confirm here does.
		m.audit(req.Name, "join", http.StatusConflict, "refused: held here until an admin confirms it")
		writeErr(w, http.StatusConflict, fmt.Sprintf("%q is held on %s since the machine that introduced it was removed: an admin there lets it back (agentctl machines confirm %s), or a new join code does", req.Name, m.Name, req.Name))
		return
	}
	if by == "" {
		m.releaseForCode(req.Name) // a person here made the code
	}
	if by != "" && m.isRemoved(req.Name) {
		// Removed since it was introduced: a token doesn't bring it back
		// (removal.go); only a fresh join with a code does.
		m.audit(req.Name, "join", http.StatusConflict, "refused: removed from the workspace since it was introduced")
		writeErr(w, http.StatusConflict, fmt.Sprintf("%q was removed from the workspace: only a new join code brings it back", req.Name))
		return
	}
	if origin != "" && m.isRemoved(origin) {
		// The member that first brought it in was removed since the token
		// was given: it would be held at once (held.go), so it isn't taken.
		m.audit(req.Name, "join", http.StatusConflict, "refused: "+origin+", which first brought it in, was removed from the workspace")
		writeErr(w, http.StatusConflict, fmt.Sprintf("%s, which first brought %q in, was removed from the workspace: only a new join code brings it in", origin, req.Name))
		return
	}
	if by == "" {
		if len(m.List()) == 0 {
			// Linked with nobody: this machine's own removal from an
			// earlier workspace goes (it would hand it to the new member).
			// The removals of others stay, for them to learn of.
			m.dropOwnRemoval()
		}
	}
	cert, certPEM, err := m.CA.SignCSR(req.Name, []byte(req.CSR))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := m.Devices.AddNode(req.Name, devices.NodeJoinScope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw), pki.Fingerprint(theirCA.Raw)); err != nil {
		if by != "" && errors.Is(err, devices.ErrOtherNode) {
			m.spendToken(req.Name)
		}
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if by == "" {
		// A fresh join with a code: a record newer than the machine's
		// removal, before it is linked, so the removal isn't applied to it
		// (removal.go).
		if err := m.revive(req.Name, req.CA, nil); err != nil {
			_ = m.Devices.Remove(req.Name)
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	keyPEM, csrPEM, err := newKeyAndCSR(m.Name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	port := req.Port
	if port == "" {
		port = DefaultPort
	}
	m.mu.Lock()
	if m.pending == nil {
		m.pending = map[string]pendingKey{}
	}
	m.pending[req.Name] = pendingKey{keyPEM: keyPEM, expires: m.clock().Add(JoinCodeTTL), by: by}
	m.mu.Unlock()
	if err := m.put(Machine{Name: req.Name, Address: net.JoinHostPort(host, port), CA: req.CA,
		CAFingerprint: pki.Fingerprint(theirCA.Raw), Key: string(keyPEM), Joined: m.clock().UTC(), IntroducedBy: by, Origin: origin}); err != nil {
		// Not joined: the device goes again, so a try later isn't refused
		// for a name already taken.
		_ = m.Devices.Remove(req.Name)
		m.mu.Lock()
		delete(m.pending, req.Name)
		m.mu.Unlock()
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	how := ""
	if by != "" {
		how = ", introduced by " + by
	}
	m.audit(req.Name, "join", http.StatusOK, "scope "+string(devices.NodeJoinScope)+how)
	log.Printf("node: %s joined (scope %s%s)", req.Name, devices.NodeJoinScope, how)
	writeJSON(w, http.StatusOK, joinAnswer{Name: m.Name, Cert: string(certPEM), CSR: string(csrPEM)})
}

// dropStaleJoins drops the machines whose join here never finished (no
// certificate came back with join/finish) once JoinCodeTTL is over: the
// joining machine stopped, or this one restarted and lost the key it was
// waiting with. Kept, such an entry fails at every dial, shows out of
// reach with no reason, and holds back the feed's tombstones. Its device
// and its machines.json entry go; a join again starts afresh.
func (m *Manager) dropStaleJoins() {
	now := m.clock()
	for _, x := range m.List() {
		if x.Cert != "" {
			continue
		}
		m.mu.Lock()
		p, waiting := m.pending[x.Name]
		m.mu.Unlock()
		if waiting && now.Before(p.expires) || !waiting && now.Sub(x.Joined) < JoinCodeTTL {
			continue
		}
		if dropped, err := m.dropUnfinished(x.Name); err != nil || !dropped {
			continue // finished meanwhile, or machines.json can't be read now: next turn
		}
		m.mu.Lock()
		delete(m.pending, x.Name)
		m.mu.Unlock()
		if m.Devices != nil {
			_ = m.Devices.Remove(x.Name)
		}
		m.dropClient(x.Name)
		m.audit(x.Name, "join", http.StatusGatewayTimeout, "its join didn't finish within "+JoinCodeTTL.String()+": dropped")
		log.Printf("node: %s's join didn't finish within %s: dropped (a join again starts afresh)", x.Name, JoinCodeTTL)
	}
}

// ServeJoinFinish: POST /node/v1/join/finish from a node that just joined:
// this machine's certificate there, for the request ServeJoin sent.
func (m *Manager) ServeJoinFinish(w http.ResponseWriter, r *http.Request, d devices.Device) {
	var b struct {
		Cert string `json:"cert"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, "bad json")
		return
	}
	m.mu.Lock()
	p, ok := m.pending[d.Name]
	delete(m.pending, d.Name)
	m.mu.Unlock()
	x, known := m.Get(d.Name)
	if !ok || !known || m.clock().After(p.expires) {
		writeErr(w, http.StatusConflict, "no join in progress for "+d.Name)
		return
	}
	cert, err := parseCert([]byte(b.Cert))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	theirCA, _ := parseCert([]byte(x.CA))
	if theirCA == nil || cert.CheckSignatureFrom(theirCA) != nil || !keyMatches(p.keyPEM, cert) {
		writeErr(w, http.StatusBadRequest, "that certificate isn't for the key this machine asked about, or isn't from "+d.Name+"'s CA")
		return
	}
	if m.isRemoved(d.Name) {
		// Removed while its join was under way (the removal came between
		// join and join/finish): not linked, and nobody is told of it.
		_ = m.forget(d.Name, "removed from the workspace before its join finished")
		writeErr(w, http.StatusConflict, d.Name+" was removed from the workspace before its join finished")
		return
	}
	x.Cert = b.Cert
	if err := m.put(x); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Linked both ways: every token for the name is spent (whichever way it
	// joined), and this machine, which took d in, introduces it to the
	// others (introduce.go), all but the one that introduced it here.
	m.spendToken(d.Name)
	m.ensureSelf()
	m.introduceAll(d.Name, p.by)
	writeJSON(w, http.StatusOK, m.hello())
}

// ServeHello: GET /node/v1/hello, for nodes: the heartbeat's answer.
func (m *Manager) ServeHello(w http.ResponseWriter, r *http.Request, d devices.Device) {
	writeJSON(w, http.StatusOK, m.hello())
}

// leaveBody is POST /node/v1/leave: why the calling machine sends it.
type leaveBody struct {
	Why string `json:"why,omitempty"` // leaveRemoved, leaveLeft; empty from a machine on 0.8.0 or older
}

// ServeLeave: POST /node/v1/leave: the calling machine removed this one, or
// left; it is forgotten here too. A removal of this machine comes as a
// record first (removal.go): that one makes it leave every member, acted
// on here at once when the caller says it removed this machine.
func (m *Manager) ServeLeave(w http.ResponseWriter, r *http.Request, d devices.Device) {
	var b leaveBody
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) // an older machine sends {}
	why := "left the workspace (told by " + d.Name + ")"
	if b.Why == leaveRemoved {
		why = "removed this machine from the workspace"
	} else if r, ok := m.listed(d.Name); ok && r.Removed && r.AddedBy != d.Name && r.CAFingerprint == m.linkedCA(d.Name) {
		// A removed machine says goodbye after its removal record came in:
		// say who removed it, as acting on the record would have. Only a
		// removal of the machine as it is linked here (its CA) counts.
		why = "removed from the workspace by " + r.AddedBy
	}
	if err := m.forget(d.Name, why); err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if b.Why == leaveRemoved {
		// The removal record came first (POST /node/v1/members): act on it
		// now rather than at the next turn of the link loop. That leaves
		// once (removedHere, its shared feed starting over); a removal
		// already acted on, or under way, is left alone.
		m.applyRemovals(context.WithoutCancel(r.Context()))
	}
	w.WriteHeader(http.StatusNoContent)
}

// linkedCA is the CA fingerprint name is linked with here ("" when it
// isn't linked).
func (m *Manager) linkedCA(name string) string {
	x, _ := m.Get(name)
	return x.CAFingerprint
}

// forget takes a machine out here: its device first (its certificate stops
// working at once), then its entry in machines.json. An entry that can't be
// dropped now (machines.json can't be read or written) is the error: the
// machine no longer has any rights here, and forgetting it again clears it.
// Nothing on the shared feed changes: the placement rules that name it stay
// (they never match while it is away, and every machine forgets it at its
// own time); agentctl machines start-on --drop <rule> removes one.
func (m *Manager) forget(name, why string) error { return m.forgetWith(name, why, false) }

// finishError: a join's last step (join/finish) failed; the join may be
// tried again with the same request.
type finishError struct{ err error }

func (e *finishError) Error() string { return e.err.Error() }
func (e *finishError) Unwrap() error { return e.err }

// forgetWith is forget; keepIntros keeps the introduction tokens for and
// from the machine (a join with a token that didn't finish, tried again).
func (m *Manager) forgetWith(name, why string, keepIntros bool) error {
	_ = m.Devices.Remove(name)
	if m.Views != nil {
		m.Views.Drop(name, viewpass.EndedRemoved) // its view of this machine ends with its certificate
	}
	m.vmu.Lock()
	delete(m.viewing, name) // and this machine's view of it
	m.vmu.Unlock()
	if err := m.drop(name); err != nil {
		m.audit(name, "remove", http.StatusInternalServerError, why+"; still in machines.json: "+err.Error())
		log.Printf("node: %s %s, but it is still in machines.json: %v", name, why, briefErr(err))
		return fmt.Errorf("%s's certificate no longer works here, but it is still listed: %w", name, err)
	}
	m.forgetRemote(name)
	m.dropClient(name)
	m.dropMember(name)
	if !keepIntros {
		m.forgetIntros(name)
	}
	m.cutStreams(name, name+" is no longer in the workspace")
	m.audit(name, "remove", http.StatusOK, why)
	log.Printf("node: %s %s", name, why)
	return nil
}

// forgetRemoved is forget for a removal applyRemovals read (r): only while
// r is still the record for its name. The check, the drop of the link and
// device, and the drop of the tokens are one step under wmu, so a fresh
// join's record or an introduction that came in first (ServeMembers and
// ServeIntroduce don't wait for applyRemovals) stops it, and one that
// comes in after it is kept: the record list isn't touched (it holds the
// removal), nor are tokens issued later. The rest (the feed's index, the
// client, the streams) comes after wmu: the feed takes the member list
// under its own lock. No new link to the name can start meanwhile: joins
// wait while applyRemovals runs (ServeJoin). forgot: false when r was
// replaced and nothing was done.
func (m *Manager) forgetRemoved(r workspace.Member, why string) (forgot bool, err error) {
	name := r.Name
	m.wmu.Lock()
	if cur, ok := m.loadMembers()[name]; !ok || !cur.Removed || cur.Added != r.Added {
		m.wmu.Unlock()
		return false, nil
	}
	_ = m.Devices.Remove(name)
	if m.Views != nil {
		// Its view of this machine ends with its certificate, as when it
		// is removed here (forgetWith): a removal learned from another
		// member is the usual way, and the machine may never say goodbye.
		m.Views.Drop(name, viewpass.EndedRemoved)
	}
	if err := m.drop(name); err != nil {
		m.wmu.Unlock()
		m.audit(name, "remove", http.StatusInternalServerError, why+"; still in machines.json: "+err.Error())
		log.Printf("node: %s %s, but it is still in machines.json: %v", name, why, briefErr(err))
		return true, fmt.Errorf("%s's certificate no longer works here, but it is still listed: %w", name, err)
	}
	m.forgetIntrosLocked(name)
	m.wmu.Unlock()
	m.vmu.Lock()
	delete(m.viewing, name) // this machine's view of it, and its token (as forgetWith does)
	m.vmu.Unlock()
	m.forgetRemote(name)
	m.dropClient(name)
	m.cutStreams(name, name+" is no longer in the workspace")
	m.audit(name, "remove", http.StatusOK, why)
	log.Printf("node: %s %s", name, why)
	return true, nil
}

// ---- the joining machine's side -----------------------------------------------------------------

// Join joins the workspace of the machine at address with a code it made.
// That machine then introduces this one to the other members
// (introduce.go), which this machine joins as their tokens come.
func (m *Manager) Join(ctx context.Context, address, code string) (Machine, error) {
	secret, fp, err := parseCode(code)
	if err != nil {
		return Machine{}, err
	}
	addr := address
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), DefaultPort)
	}

	if devices.Reserved(m.Name) {
		return Machine{}, errorf("this machine is called %q, a name kept for the deck itself: set another machineName in config.json (its projects' folders, links and map tiles move to the new name at the restart), restart and join again", m.Name)
	}
	if in := m.List(); len(in) > 0 {
		names := make([]string, len(in))
		for i, x := range in {
			names[i] = x.Name
		}
		return Machine{}, errorf("this machine is in a workspace already (with %s): run `agentctl machines leave` first; a member's code joins this machine to every member", strings.Join(names, ", "))
	}
	// 1. Its CA, checked against the code; its listener must be signed by it.
	probe := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // checked by checkCA against the code
	}}}
	ca, theirCA, err := m.checkCA(ctx, probe, addr, fp)
	if err != nil { // before the code is sent: it stays good, and nothing is added on either side
		return Machine{}, err
	}
	// Linked with nobody, and the machine at the address is the one that
	// made the code: what is left of an earlier workspace (its own
	// removal, introductions) goes; the new one's list comes with the
	// link. Not before: a typo in the address keeps the removal this
	// machine answers its old members with.
	m.wipeMembers()
	m.clearIntros()

	// 2 to 4: join with the code.
	keyPEM, csrPEM, err := newKeyAndCSR(m.Name)
	if err != nil {
		return Machine{}, err
	}
	x, err := m.joinWith(ctx, addr, ca.Name, theirCA, ca.CA, joinRequest{
		Code: secret, Name: m.Name, CSR: string(csrPEM), CA: string(m.CA.PEM), Port: m.DevicePort,
	}, keyPEM, nil, "", "")
	if err != nil {
		return Machine{}, err
	}
	m.audit(x.Name, "join", http.StatusOK, "joined its workspace, scope "+string(devices.NodeJoinScope))
	log.Printf("node: joined %s at %s", x.Name, addr)
	return x, nil
}

// joinWith is a join's steps 2 to 4 with the machine at addr, whose CA was
// checked (theirCA): req carries a code or an introduction token, and the
// request for keyPEM's certificate there. announced is where else it may be
// (an introduction's addresses).
//
// introducedBy is who introduced that machine (a join with a token; "": a
// code). Such a join that doesn't finish keeps its token here: the next try
// sends the same request again (introduce.go).
func (m *Manager) joinWith(ctx context.Context, addr, name string, theirCA *x509.Certificate, theirCAPEM string, req joinRequest, keyPEM []byte, announced []string, introducedBy, origin string) (Machine, error) {
	base := "https://" + addr

	// 2. Join with the code or token.
	var ans joinAnswer
	if _, err := post(ctx, Pinned(theirCA, nil), base+"/node/v1/join", req, &ans); err != nil {
		return Machine{}, err
	}
	if ans.Name != name {
		return Machine{}, errorf("%s answered as %q, then as %q: not joining", addr, name, ans.Name)
	}

	// 3. Its certificate here, and how to reach it.
	cert, certPEM, err := m.CA.SignCSR(ans.Name, []byte(ans.CSR))
	if err != nil {
		return Machine{}, fmt.Errorf("%s's certificate request: %w", ans.Name, err)
	}
	if err := m.Devices.AddNode(ans.Name, devices.NodeJoinScope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw), pki.Fingerprint(theirCA.Raw)); err != nil {
		return Machine{}, err
	}
	x := Machine{Name: ans.Name, Address: addr, CA: theirCAPEM, CAFingerprint: pki.Fingerprint(theirCA.Raw),
		Cert: ans.Cert, Key: string(keyPEM), Joined: m.clock().UTC(), Announced: cleanAddresses(announced), IntroducedBy: introducedBy, Origin: origin}
	if err := m.put(x); err != nil {
		_ = m.Devices.Remove(ans.Name) // not joined: a try later isn't refused for the name
		return Machine{}, err
	}

	// 4. Hand it its certificate, with this machine's new one.
	client, err := m.Client(x)
	if err != nil {
		return Machine{}, err
	}
	if _, err := post(ctx, client, base+"/node/v1/join/finish", map[string]string{"cert": string(certPEM)}, nil); err != nil {
		_ = m.forgetWith(x.Name, "join didn't finish: "+err.Error(), introducedBy != "")
		return Machine{}, &finishError{fmt.Errorf("joining %s didn't finish: %w", x.Name, err)}
	}
	// Its clock first, so this machine's own record is dated after
	// everything the member has seen (a removal of this machine among it):
	// a clock behind would date it before (removal.go). One hello; a
	// machine from before clocks sends none, and nothing is observed.
	var hello Hello
	hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if _, err := get(hctx, client, base+"/node/v1/hello", &hello); err == nil && !hello.Clock.IsZero() {
		_, _ = m.HLC().Observe(hello.Clock)
	}
	cancel()
	m.ensureSelf()
	return x, nil
}

// Client calls a machine: its listener is checked against its CA (pinned,
// not its host name, which may differ from the address used), and this
// machine shows the certificate it holds there.
func (m *Manager) Client(x Machine) (*http.Client, error) {
	if x.Held != nil {
		return nil, fmt.Errorf("%s is %w; agentctl machines confirm %s lets it back", x.Name, errHeld, x.Name)
	}
	theirCA, err := parseCert([]byte(x.CA))
	if err != nil {
		return nil, err
	}
	var certs []tls.Certificate
	if x.Cert != "" {
		c, err := tls.X509KeyPair([]byte(x.Cert), []byte(x.Key))
		if err != nil {
			return nil, fmt.Errorf("the certificate for %s: %w", x.Name, err)
		}
		certs = append(certs, c)
	}
	return Pinned(theirCA, certs), nil
}

// StreamClient is the client for attach streams to x: as Client, on
// HTTP/2, with pings.
func (m *Manager) StreamClient(x Machine) (*http.Client, error) {
	if x.Held != nil {
		return nil, fmt.Errorf("%s is %w; agentctl machines confirm %s lets it back", x.Name, errHeld, x.Name)
	}
	theirCA, err := parseCert([]byte(x.CA))
	if err != nil {
		return nil, err
	}
	var certs []tls.Certificate
	if x.Cert != "" {
		c, err := tls.X509KeyPair([]byte(x.Cert), []byte(x.Key))
		if err != nil {
			return nil, fmt.Errorf("the certificate for %s: %w", x.Name, err)
		}
		certs = append(certs, c)
	}
	return pinnedStreams(theirCA, certs), nil
}

// Pinned is an HTTPS client that trusts only servers signed by ca. It
// speaks HTTP/1.1: a connection that went dead without closing is given up
// with the call that waited on it, and the next call dials afresh.
func Pinned(ca *x509.Certificate, certs []tls.Certificate) *http.Client {
	// A connection nobody used for a minute is closed (IdleConnTimeout). The
	// link's heartbeat, every 10 s, keeps its own one open; this ends the
	// rest (a machine forgotten, an address given up).
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{IdleConnTimeout: time.Minute, TLSClientConfig: pinnedTLS(ca, certs)}}
}

// StreamPing is how long an attach stream's connection may stay silent
// before it is pinged, and how long the ping may go unanswered before the
// connection is closed.
var StreamPing = 5 * time.Second

// pinnedStreams is the client for attach streams (HTTP/2, which carries a
// stream both ways at once): checked as Pinned, and a connection that stops
// answering its pings is closed, with every stream on it.
func pinnedStreams(ca *x509.Certificate, certs []tls.Certificate) *http.Client {
	return &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: pinnedTLS(ca, certs),
		HTTP2: &http.HTTP2Config{SendPingTimeout: StreamPing, PingTimeout: StreamPing}}}
}

// pinnedTLS: TLS 1.3, certs shown, and the server's certificate checked
// against ca (not its host name, which may differ from the address used).
func pinnedTLS(ca *x509.Certificate, certs []tls.Certificate) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: certs,
		InsecureSkipVerify: true, // replaced by the check against ca, below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no server certificate")
			}
			leaf, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return err
			}
			return checkServer(leaf, ca)
		},
	}
}

// checkCA is the first step of joining, the same for Join and for the
// dashboard's Check: it fetches the CA of the machine at addr, compares it
// with the fingerprint in the code, wants its listener to answer with a
// server certificate of that CA that hasn't expired (checkServer), and
// refuses a name that can't join here. The code is never sent.
func (m *Manager) checkCA(ctx context.Context, probe *http.Client, addr, fp string) (caAnswer, *x509.Certificate, error) {
	var ca caAnswer
	resp, err := get(ctx, probe, "https://"+addr+"/node/v1/ca", &ca)
	if err != nil {
		return ca, nil, reachErr(addr, err) // said from the user's side
	}
	theirCA, err := parseCert([]byte(ca.CA))
	if err != nil {
		return ca, nil, fmt.Errorf("%s sent no CA: %w", addr, err)
	}
	if caShort(theirCA.Raw) != fp {
		return ca, nil, errorf("%s isn't the machine that made this code (its CA fingerprint differs): check the address", addr)
	}
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return ca, nil, errorf("%s answers with no certificate: don't join it", addr)
	}
	if err := checkServer(resp.TLS.PeerCertificates[0], theirCA); err != nil {
		return ca, nil, errorf("%s: %v: don't join it", addr, err)
	}
	switch {
	case devices.Reserved(ca.Name):
		return ca, nil, errorf("%s is called %q, a name kept for the deck itself: set another machineName in its config.json (its folders, links and map tiles move with it), restart it and make a new code", addr, ca.Name)
	case ca.Name == m.Name:
		return ca, nil, errorf("%s has this machine's name, %q: give one of them another name (machineName in config.json, then restart it: its folders, links and map tiles move to the new name)", addr, m.Name)
	}
	return ca, theirCA, nil
}

// checkServer: leaf may answer as the machine whose CA is ca. Signed by
// that CA, in date, and a server certificate: the CA also signs client
// certificates (boards, phones, other machines' node certificates), and
// none of those may pass for the machine's listener. The deck's own
// listener certificate has always carried ExtKeyUsageServerAuth
// (pki.CA.ServerCert), device and node certificates only ClientAuth
// (pki.CA.SignDevice).
func checkServer(leaf, ca *x509.Certificate) error {
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		return errors.New("the server's certificate isn't from the machine's CA")
	}
	if now := time.Now(); now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return errors.New("the server's certificate has expired")
	}
	if !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		return errors.New("the server's certificate isn't a server certificate (a device's?)")
	}
	return nil
}

// ---- helpers ------------------------------------------------------------------------------------

func newKeyAndCSR(name string) (keyPEM, csrPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}}, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), nil
}

func parseCert(p []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(p)
	if b == nil || b.Type != "CERTIFICATE" {
		return nil, errors.New("not a PEM certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}

// keyMatches: cert is for the key in keyPEM.
func keyMatches(keyPEM []byte, cert *x509.Certificate) bool {
	b, _ := pem.Decode(keyPEM)
	if b == nil {
		return false
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return false
	}
	pub, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return false
	}
	cpub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	return ok && pub.PublicKey.Equal(cpub)
}

func get(ctx context.Context, c *http.Client, url string, out any) (*http.Response, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	return do(c, req, out)
}

func post(ctx context.Context, c *http.Client, url string, in, out any) (*http.Response, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // "<" as one byte: the shared feed's batches are sized that way
	_ = enc.Encode(in)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, &buf)
	req.Header.Set("Content-Type", "application/json")
	return do(c, req, out)
}

func do(c *http.Client, req *http.Request, out any) (*http.Response, error) {
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return resp, &statusError{code: resp.StatusCode, msg: e.Error}
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
			return resp, err
		}
	}
	return resp, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
