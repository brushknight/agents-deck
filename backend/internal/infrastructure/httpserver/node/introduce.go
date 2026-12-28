package node

// Introductions: joining via any member joins every member.
//
// N joins the workspace with a code from B (join.go). B and N cross-sign as
// before. Then, for every other machine M that B is linked with:
//
//  1. B sends M an introduction: a call in B's outbox for M (path
//     /node/v1/introduce, body {"member"}: N's record, signed by B). So it
//     waits there while M is out of reach and survives a restart. Unlike
//     other calls it may run on M again when it is sent again (a new
//     token), and M keeps no copy of its answer (outbox.go runOnce).
//  2. M checks it: B holds admin scope on M, the record is signed by B's CA
//     (pinned on M), N's name is free on M or already N with the same CA. M
//     keeps N's record and answers with a one-time introduction token for N
//     (or {"already": true} when it is linked with N already).
//  3. B passes the token to N: a call in B's outbox for N (path
//     /node/v1/introduced) with M's name, CA (as B pins it) and addresses.
//  4. N joins M with the token: POST /node/v1/join on M, pinned to M's CA,
//     with {"token", "proof"} in place of a code. The proof is N's CA key's
//     signature over the token, N's name, its certificate request and its
//     CA (pki.Sign, purpose join-token/v1): the token alone doesn't make
//     anyone N. M checks the token, that it was given for N's name and CA,
//     and the proof, then M and N cross-sign as in a join with a code.
//  5. M, now linked with N, introduces N to the machines it is linked with
//     (all but B). One that is linked with N already answers {"already":
//     true}. So two machines that each took a newcomer while they couldn't
//     reach each other still end up linked with both.
//
// Protocol decisions:
//
//   - Only the machine that took a member in introduces it, never the
//     newcomer (a convention of this code: any admin member may introduce,
//     and the receiver can't tell): a machine that is in one workspace and joins another doesn't
//     merge the two (and a join with a code is refused while this machine
//     is in a workspace already).
//   - A token works for IntroTokenTTL (7 days, as long as a receiver
//     remembers which calls ran), for the name and CA it was given for,
//     and until the join it starts finishes. A retry of the same join (the
//     answer was lost) carries the same certificate request and works again;
//     any other request with that token is refused. Once the join finishes
//     the token is gone: a replay gets 401.
//   - A name linked with another CA keeps its place: such a join gets 409
//     before anything is signed, and its token is spent (join.go; the
//     device registry refuses it too). Any finished join spends every token
//     for its name.
//   - A join whose join/finish fails keeps its token and goes again with
//     the same request.
//   - Tokens are kept as their SHA-256 on the machine that gave them
//     (introductions.json, 0600); the machine that will use one keeps it,
//     and the key its certificate request is for, in its own
//     introductions.json until it joined.
//   - N tries every address it was given for M, retrying with the link's
//     backoff (1 s doubling to 60 s) while M is out of reach, until the
//     token expires. A refusal (401, 400, 409) ends it, with a line in the
//     audit log.
//   - A token given by a machine that is removed afterwards stops working,
//     and so does a token for a machine that is removed (removal.go).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/throttle"
	"github.com/brushknight/agents-deck/backend/internal/domain/workspace"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

// IntroTokenTTL is how long an introduction token works. Tunable.
var IntroTokenTTL = 7 * 24 * time.Hour

// The calls between machines that the node runs itself (not the API): they
// go through the outbox like any call.
const (
	introducePath  = "/node/v1/introduce"
	introducedPath = "/node/v1/introduced"
)

const introsFile = "introductions.json"

// nodeCall: a call the node runs itself.
func nodeCall(path string) bool { return path == introducePath || path == introducedPath }

// introduction is B → M: a new member, with its record signed by B.
type introduction struct {
	Member workspace.Member `json:"member"`
	// Origin: the member that first brought the new one in, when B is
	// passing on an introduction (step 5); OriginProof is B's CA's
	// signature over it (originStatement). Empty when B took it in itself.
	Origin      string `json:"origin,omitempty"`
	OriginProof []byte `json:"originProof,omitempty"`
}

// introAnswer is M → B: a token for the new member, or already linked.
type introAnswer struct {
	Already bool      `json:"already,omitempty"`
	Token   string    `json:"token,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
}

// introToken is B → N: join M with this token. Kept on N until it joined.
type introToken struct {
	Name      string    `json:"name"` // M
	CA        string    `json:"ca"`   // M's CA, as B pins it
	Addresses []string  `json:"addresses"`
	Token     string    `json:"token"`
	Expires   time.Time `json:"expires"`
	By        string    `json:"by"`            // B
	Key       string    `json:"key,omitempty"` // N's key for M, and its request (kept on N only)
	CSR       string    `json:"csr,omitempty"`
	// Origin: the member that first brought M in, as B has it, when that
	// isn't B itself; OriginProof is B's CA's signature over it (checked
	// when the token comes in, not kept).
	Origin      string `json:"origin,omitempty"`
	OriginProof []byte `json:"originProof,omitempty"`
}

// issued is a token this machine gave out, kept by its hash.
type issued struct {
	Hash          string    `json:"hash"`
	Name          string    `json:"name"` // the member it is for
	CAFingerprint string    `json:"caFingerprint"`
	CA            string    `json:"ca"`
	By            string    `json:"by"`               // who introduced it
	Origin        string    `json:"origin,omitempty"` // who first brought it in, when By passed that on
	Expires       time.Time `json:"expires"`
	CSR           string    `json:"csr,omitempty"` // the request the join it started carried
}

// introFile is introductions.json (0600).
type introFile struct {
	Issued  []issued     `json:"issued"`  // tokens this machine gave out
	Pending []introToken `json:"pending"` // tokens this machine holds, to join other members
}

// Pending introductions for the CLI.
type (
	// Joining is a member this machine was introduced to and will join.
	Joining struct{ Name, By string }
	// Expecting is a member introduced here that hasn't joined yet.
	Expecting struct{ Name, By string }
)

// loadIntros reads introductions.json once. wmu held.
func (m *Manager) loadIntros() *introFile {
	if m.intros != nil {
		return m.intros
	}
	f := &introFile{}
	switch o, err := filestore.Load(filepath.Join(m.stateDir(), introsFile), f); o {
	case filestore.SetAsideNow: // starts empty
		log.Printf("node: %s: %v", introsFile, briefErr(err))
		f = &introFile{}
	case filestore.NotNow:
		// Can't be read now: empty for this call only, never saved over
		// (saveIntros refuses), read again next time; as machines.json.
		log.Printf("node: %s can't be read now, so it is left as it is: %v", introsFile, briefErr(err))
		return &introFile{}
	}
	m.intros = f
	return f
}

// saveIntros writes introductions.json, without what expired. wmu held.
func (m *Manager) saveIntros() error {
	f, now := m.loadIntros(), m.clock()
	if m.intros == nil {
		return errNotRead
	}
	keepI := f.Issued[:0]
	for _, t := range f.Issued {
		if now.Before(t.Expires) {
			keepI = append(keepI, t)
		}
	}
	f.Issued = keepI
	keepP := f.Pending[:0]
	for _, p := range f.Pending {
		if now.Before(p.Expires) {
			keepP = append(keepP, p)
		}
	}
	f.Pending = keepP
	if m.Path == "" {
		return errNoDir
	}
	if err := os.MkdirAll(m.stateDir(), 0o700); err != nil {
		return err
	}
	return writeJSONFile(filepath.Join(m.stateDir(), introsFile), f)
}

// Introductions is what waits here: members this machine will join, and
// members introduced here that haven't joined yet.
func (m *Manager) Introductions() (joining []Joining, expecting []Expecting) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	f, now := m.loadIntros(), m.clock()
	for _, p := range f.Pending {
		if now.Before(p.Expires) {
			joining = append(joining, Joining{p.Name, p.By})
		}
	}
	for _, t := range f.Issued {
		if now.Before(t.Expires) {
			expecting = append(expecting, Expecting{t.Name, t.By})
		}
	}
	return joining, expecting
}

// forgetIntros drops every token for or from a machine (it was removed).
func (m *Manager) forgetIntros(name string) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.forgetIntrosLocked(name)
}

// forgetIntrosLocked is forgetIntros with wmu held.
func (m *Manager) forgetIntrosLocked(name string) {
	f := m.loadIntros()
	keepI := f.Issued[:0]
	for _, t := range f.Issued {
		if t.Name != name && t.By != name && t.Origin != name {
			keepI = append(keepI, t)
		}
	}
	f.Issued = keepI
	keepP := f.Pending[:0]
	for _, p := range f.Pending {
		if p.Name != name && p.By != name && p.Origin != name {
			keepP = append(keepP, p)
		}
	}
	f.Pending = keepP
	_ = m.saveIntros()
}

// clearIntros drops every token (this machine left the workspace).
func (m *Manager) clearIntros() {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	m.intros = &introFile{}
	_ = os.Remove(filepath.Join(m.stateDir(), introsFile))
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// tokenStatement is what the joining machine's CA signs with a token.
func tokenStatement(token, name, csr, ca string) []byte {
	b, _ := json.Marshal([]string{token, name, csr, ca})
	return b
}

// JoinProof is the proof a machine sends with an introduction token: its
// CA's signature over the token, its name, its certificate request and its
// CA (POST /node/v1/join {"token", "proof"}).
func JoinProof(ca *pki.CA, token, name, csrPEM string) ([]byte, error) {
	return ca.Sign(pki.PurposeJoinToken, tokenStatement(token, name, csrPEM, string(ca.PEM)))
}

// ---- who first brought a machine in ---------------------------------------------------------------
//
// A machine is held when the member that introduced it is removed
// (held.go). But only the first member it joins records that member: the
// first one introduces it on to the others with its own record (step 5),
// and the new machine links with the members that were there before it on
// the first one's word too (step 3). So each of those carries the origin:
// the member that first brought the machine in, as the sender has it. The
// receiver keeps it next to IntroducedBy and holds on either.
//
// The origin is the sender's word, like the introduction itself, and it is
// signed like the record: the sender's CA signs (sender, machine, the
// machine's CA, origin), and the receiver checks that against the CA it
// pins for the sender. The machine the origin is about never carries it:
// it goes from member to member in the introduction, and the receiver
// keeps it with the token's hash (issued), so the join that uses the token
// can't choose or drop it. In step 3 it does pass through nobody but the
// sender and the receiver either. A sender with no origin for the machine
// (it took it in with a code, or an admin there confirmed it) sends none.

// originStatement is what an introducer's CA signs with an origin.
func originStatement(introducer, name, caFingerprint, origin string) []byte {
	b, _ := json.Marshal([]string{introducer, name, caFingerprint, origin})
	return b
}

// originOf is who first brought x in, as this machine has it: the origin
// it was given, or the member that introduced x here. "": this machine
// took it in on its own word.
func originOf(x Machine) string {
	if x.Origin != "" {
		return x.Origin
	}
	return x.IntroducedBy
}

// signOrigin is this machine's word that origin first brought name (with
// that CA) in. No origin: no proof.
func (m *Manager) signOrigin(name, caFingerprint, origin string) []byte {
	if origin == "" {
		return nil
	}
	sig, err := m.CA.Sign(pki.PurposeIntroOrigin, originStatement(m.Name, name, caFingerprint, origin))
	if err != nil {
		log.Printf("node: %s's origin not signed: %v", name, briefErr(err))
		return nil
	}
	return sig
}

// checkOrigin checks the origin from sent with name: a machine name, and
// signed by from's CA as pinned here.
func (m *Manager) checkOrigin(from, name, caFingerprint, origin string, proof []byte) error {
	if origin == "" {
		return nil
	}
	if err := devices.ValidName(origin); err != nil && !errors.Is(err, devices.ErrReservedName) {
		return fmt.Errorf("the origin %q isn't a machine name", origin)
	}
	x, ok := m.Get(from)
	if !ok {
		return fmt.Errorf("%s isn't linked here", from)
	}
	ca, err := parseCert([]byte(x.CA))
	if err != nil {
		return fmt.Errorf("%s's CA: %w", from, err)
	}
	if pki.Verify(ca, pki.PurposeIntroOrigin, originStatement(from, name, caFingerprint, origin), proof) != nil {
		return fmt.Errorf("the origin of %s isn't signed by %s's CA", name, from)
	}
	return nil
}

// ---- the machine that took a member in (B) ------------------------------------------------------

// introduceAll introduces a machine this one just took in to every other
// machine it is linked with, but except (the one that introduced it here).
func (m *Manager) introduceAll(name, except string) {
	x, ok := m.Get(name)
	if !ok {
		return
	}
	// A machine taken in with a code: an admin's fresh invitation, which
	// undoes an earlier removal (workspace.Undoes; ServeJoin's revive wrote
	// that record already); with a token, it doesn't. Either way a removal
	// that came meanwhile wins: checked under the lock the record is
	// written with, and the machine is forgotten (removal.go).
	r, err := m.record(name, x.CA, x.dialable(), except == "")
	if err == nil {
		_, err = m.take(r, true)
	}
	if errors.Is(err, errRemovedHere) {
		_ = m.forget(name, "removed from the workspace while it joined")
		return
	}
	if err != nil {
		log.Printf("node: %s's member record not kept: %v", name, briefErr(err))
		return
	}
	// Passed on with who first brought it in (the member whose token it
	// joined here with, or the origin that one gave); none after a code.
	origin := originOf(x)
	body, _ := json.Marshal(introduction{Member: r, Origin: origin, OriginProof: m.signOrigin(name, r.CAFingerprint, origin)})
	for _, y := range m.List() {
		if y.Name == name || y.Name == except {
			continue
		}
		c, err := m.Enqueue(y.Name, m.Name, http.MethodPost, introducePath, body)
		if err != nil {
			log.Printf("node: introducing %s to %s: %v", name, y.Name, briefErr(err))
			continue
		}
		m.audit(y.Name, "introduce", http.StatusAccepted, "introducing "+name+", key "+c.Key)
	}
}

// introduced handles M's answer to an introduction this machine sent: the
// token goes on to the new member, in this machine's outbox for it. false:
// it couldn't be kept there, so the introduction stays in the outbox and
// goes again.
func (m *Manager) introduced(to string, c machines.Call, a machines.Answer) bool {
	var in introduction
	_ = json.Unmarshal(c.Body, &in)
	newcomer := in.Member.Name
	if a.Code != http.StatusOK {
		var e struct{ Error string }
		_ = json.Unmarshal(a.Body, &e)
		m.audit(to, "introduce", a.Code, "introducing "+newcomer+": "+e.Error)
		log.Printf("node: %s refused the introduction of %s: %s", to, newcomer, e.Error)
		return true
	}
	var ans introAnswer
	if json.Unmarshal(a.Body, &ans) != nil || ans.Already || ans.Token == "" {
		return true
	}
	x, ok := m.Get(to)
	if !ok {
		return true // removed meanwhile
	}
	// With who first brought `to` in, as this machine has it: the new
	// member links with it on this machine's word.
	origin := originOf(x)
	body, _ := json.Marshal(introToken{Name: to, CA: x.CA, Addresses: x.dialable(), Token: ans.Token, Expires: ans.Expires, By: m.Name,
		Origin: origin, OriginProof: m.signOrigin(to, x.CAFingerprint, origin)})
	if _, err := m.Enqueue(newcomer, m.Name, http.MethodPost, introducedPath, body); err != nil {
		if _, known := m.Get(newcomer); !known {
			return true // the new member was removed meanwhile: nobody to pass it to
		}
		log.Printf("node: passing %s's token to %s: %v; the introduction goes again", to, newcomer, briefErr(err))
		return false
	}
	return true
}

// scrubToken is an answer as the outbox keeps it for the CLI: without the
// token.
func scrubToken(c machines.Call, a machines.Answer) machines.Answer {
	if c.Path != introducePath {
		return a
	}
	var ans introAnswer
	if json.Unmarshal(a.Body, &ans) == nil && ans.Token != "" {
		ans.Token = ""
		a.Body, _ = json.Marshal(ans)
	}
	return a
}

// ---- the calls a node runs itself ---------------------------------------------------------------

// runNodeCall runs an introduction call another machine sent (through the
// outbox; it may run again when sent again).
func (m *Manager) runNodeCall(from devices.Device, c machines.Call) (int, []byte) {
	if from.Scope != access.Admin {
		m.audit(from.Name, "introduce", http.StatusForbidden, "refused: scope "+string(from.Scope)+", needs admin")
		b, _ := json.Marshal(map[string]string{"error": from.Name + " may not introduce machines on " + m.Name + ": that needs admin, it has " + string(from.Scope)})
		return http.StatusForbidden, b
	}
	var code int
	var out any
	switch c.Path {
	case introducePath:
		code, out = m.serveIntroduce(from, c.Body)
	case introducedPath:
		code, out = m.serveIntroduced(from, c.Body)
	}
	if e, ok := out.(error); ok {
		out = map[string]string{"error": e.Error()}
	}
	b, _ := json.Marshal(out)
	return code, b
}

// linkedAs says whether this machine is linked with name, and with which CA.
func (m *Manager) linkedAs(name, fp string) (linked bool, err error) {
	x, ok := m.Get(name)
	switch {
	case !ok:
		return false, nil
	case x.CAFingerprint != fp:
		return true, fmt.Errorf("%s is linked here already, with another CA", name)
	}
	return true, nil
}

// serveIntroduce is M: a member (from) introduces a new one.
func (m *Manager) serveIntroduce(from devices.Device, body []byte) (int, any) {
	var in introduction
	if err := json.Unmarshal(body, &in); err != nil {
		return http.StatusBadRequest, errors.New("bad json")
	}
	r := in.Member
	if r.AddedBy != from.Name {
		return http.StatusBadRequest, errors.New("an introduction carries the introducer's own record")
	}
	if r.Name == m.Name {
		return http.StatusConflict, fmt.Errorf("%q is this machine's name", r.Name)
	}
	if rm, ok := m.listed(r.Name); ok && rm.Removed && !workspace.Undoes(r, rm) {
		// Checked before anything is taken (removal.go).
		m.audit(from.Name, "introduce", http.StatusConflict, "introducing "+r.Name+": it was removed from the workspace")
		return http.StatusConflict, fmt.Errorf("%s was removed from the workspace", r.Name)
	}
	if linked, err := m.linkedAs(r.Name, r.CAFingerprint); err != nil {
		return http.StatusConflict, err
	} else if linked {
		return http.StatusOK, introAnswer{Already: true}
	}
	if err := m.checkOrigin(from.Name, r.Name, r.CAFingerprint, in.Origin, in.OriginProof); err != nil {
		m.audit(from.Name, "introduce", http.StatusBadRequest, "introducing "+r.Name+": "+err.Error())
		return http.StatusBadRequest, err
	}
	if in.Origin != "" && m.isRemoved(in.Origin) {
		// It would be held the moment it joined (held.go): not taken.
		m.audit(from.Name, "introduce", http.StatusConflict, "introducing "+r.Name+": "+in.Origin+", which first brought it in, was removed from the workspace")
		return http.StatusConflict, fmt.Errorf("%s, which first brought %s in, was removed from the workspace: only a join code brings %s in", in.Origin, r.Name, r.Name)
	}
	if d, ok := m.Devices.Get(r.Name); ok && d.Kind != devices.Node {
		return http.StatusConflict, fmt.Errorf("a %s device is already called %q on %s", d.Kind, r.Name, m.Name)
	}
	// Kept only once the checks passed: a refused introduction leaves nothing.
	if _, err := m.takeMember(r); errors.Is(err, workspace.ErrOtherCA) {
		// Audited as member-conflict: a name keeps the CA it was first
		// listed with here.
		return http.StatusConflict, fmt.Errorf("%s is a member already, with another CA: the first one stays", r.Name)
	} else if err != nil {
		m.audit(from.Name, "introduce", http.StatusBadRequest, "introducing "+r.Name+": "+err.Error())
		return http.StatusBadRequest, fmt.Errorf("%s's record: %w", r.Name, err)
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return http.StatusInternalServerError, err
	}
	token := hex.EncodeToString(b)
	exp := m.clock().Add(IntroTokenTTL).UTC()
	m.wmu.Lock()
	f := m.loadIntros()
	f.Issued = append(f.Issued, issued{Hash: tokenHash(token), Name: r.Name, CAFingerprint: r.CAFingerprint, CA: r.CA, By: from.Name, Origin: in.Origin, Expires: exp})
	f.Issued = keepNewest(f.Issued, r.Name, maxTokensPerName)
	err := m.saveIntros()
	m.wmu.Unlock()
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("the token can't be kept now: %w", err)
	}
	m.audit(from.Name, "introduce", http.StatusOK, "introduced "+r.Name+"; a token for it until "+exp.Format(time.RFC3339))
	log.Printf("node: %s introduced %s", from.Name, r.Name)
	return http.StatusOK, introAnswer{Token: token, Expires: exp}
}

// serveIntroduced is N: the member it joined (from) passes on a token for
// another member.
func (m *Manager) serveIntroduced(from devices.Device, body []byte) (int, any) {
	var t introToken
	if err := json.Unmarshal(body, &t); err != nil || t.Token == "" {
		return http.StatusBadRequest, errors.New("bad json")
	}
	if err := devices.ValidName(t.Name); err != nil || t.Name == m.Name {
		return http.StatusBadRequest, fmt.Errorf("machine name %q", t.Name)
	}
	ca, err := parseCert([]byte(t.CA))
	if err != nil || !ca.IsCA {
		return http.StatusBadRequest, fmt.Errorf("%s's CA isn't a CA certificate", t.Name)
	}
	if linked, err := m.linkedAs(t.Name, pki.Fingerprint(ca.Raw)); err != nil {
		return http.StatusConflict, err
	} else if linked {
		return http.StatusOK, introAnswer{Already: true}
	}
	if err := m.checkOrigin(from.Name, t.Name, pki.Fingerprint(ca.Raw), t.Origin, t.OriginProof); err != nil {
		m.audit(from.Name, "introduce", http.StatusBadRequest, "to "+t.Name+": "+err.Error())
		return http.StatusBadRequest, err
	}
	if t.Origin != "" && m.isRemoved(t.Origin) {
		m.audit(from.Name, "introduce", http.StatusConflict, "to "+t.Name+": "+t.Origin+", which first brought it in, was removed from the workspace")
		return http.StatusConflict, fmt.Errorf("%s, which first brought %s in, was removed from the workspace", t.Origin, t.Name)
	}
	t.OriginProof = nil // checked: the origin is kept, the proof isn't
	// A token works at most IntroTokenTTL: an introducer can't make one
	// that is kept here for longer.
	if limit := m.clock().Add(IntroTokenTTL).UTC(); t.Expires.IsZero() || t.Expires.After(limit) {
		t.Expires = limit
	}
	keyPEM, csrPEM, err := newKeyAndCSR(m.Name)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	t.By, t.Addresses, t.Key, t.CSR = from.Name, cleanAddresses(t.Addresses), string(keyPEM), string(csrPEM)
	m.wmu.Lock()
	f := m.loadIntros()
	for _, p := range f.Pending {
		if p.Token == t.Token { // the same token passed on again (sent twice): kept once
			m.wmu.Unlock()
			return http.StatusAccepted, map[string]string{"joining": t.Name}
		}
	}
	f.Pending = append(f.Pending, t)
	f.Pending = keepNewestPending(f.Pending, t.Name, maxTokensPerName)
	err = m.saveIntros()
	wake := m.introWake()
	m.wmu.Unlock()
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("the token can't be kept now: %w", err)
	}
	select {
	case wake <- struct{}{}:
	default:
	}
	m.audit(from.Name, "introduce", http.StatusAccepted, "to "+t.Name+": joining it")
	return http.StatusAccepted, map[string]string{"joining": t.Name}
}

// introWake is the channel that wakes the loop using tokens. wmu held.
func (m *Manager) introWake() chan struct{} {
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
	}
	return m.wake
}

// ---- the new member (N) -------------------------------------------------------------------------

// introLoop uses the tokens this machine holds until ctx ends: each one is
// tried at once, then with backoff while its machine is out of reach.
func (m *Manager) introLoop(ctx context.Context, tm timings) {
	next := map[string]time.Time{}     // token → not before
	wait := map[string]time.Duration{} // token → the last backoff
	fails := map[string]int{}          // token → finishes failed in a row
	m.wmu.Lock()
	wake := m.introWake()
	m.wmu.Unlock()
	t := time.NewTicker(tm.watch)
	defer t.Stop()
	for {
		m.wmu.Lock()
		pending := append([]introToken(nil), m.loadIntros().Pending...)
		m.wmu.Unlock()
		pending = newestFirst(pending) // an older token may be spent already
		for _, p := range pending {
			if ctx.Err() != nil {
				return
			}
			if m.clock().Before(next[p.Token]) {
				continue
			}
			err := m.useToken(ctx, p)
			var refused *refusedError
			var finish *finishError
			if errors.As(err, &finish) {
				fails[p.Token]++
			} else {
				delete(fails, p.Token)
			}
			if finishRefused(err, fails[p.Token]) {
				err = &refusedError{err.Error() + " (" + strconv.Itoa(fails[p.Token]) + " times in a row)"}
			}
			m.noteJoinErr(p.Name, err)
			switch {
			case err == nil:
				m.dropPending(p.Token)
				delete(next, p.Token)
				delete(wait, p.Token)
			case errors.As(err, &refused) || !m.clock().Before(p.Expires):
				m.dropPending(p.Token)
				delete(fails, p.Token)
				delete(next, p.Token)
				delete(wait, p.Token)
				m.audit(p.Name, "join", http.StatusUnauthorized, "introduced by "+p.By+": "+err.Error())
				log.Printf("node: joining %s (introduced by %s) failed: %v", p.Name, p.By, err)
			default:
				if wait[p.Token] == 0 { // said once per token: it retries quietly
					log.Printf("node: joining %s (introduced by %s): %v; trying again", p.Name, p.By, err)
				}
				wait[p.Token] = throttle.Double(wait[p.Token], tm.backoffMin, tm.backoffMax)
				next[p.Token] = m.clock().Add(wait[p.Token])
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-wake:
		}
	}
}

// dropPending forgets a token this machine held.
func (m *Manager) dropPending(token string) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	f := m.loadIntros()
	keep := f.Pending[:0]
	for _, p := range f.Pending {
		if p.Token != token {
			keep = append(keep, p)
		}
	}
	f.Pending = keep
	_ = m.saveIntros()
}

// newestFirst orders held tokens by when they expire, the latest first
// (the newest introduction).
func newestFirst(ps []introToken) []introToken {
	out := slices.Clone(ps)
	slices.SortStableFunc(out, func(a, b introToken) int { return b.Expires.Compare(a.Expires) })
	return out
}

// maxFinishFails is how many joins in a row may fail at their last step
// (join/finish) with a refusal (4xx) before the token is given up: a finish
// the other machine keeps refusing would otherwise start a whole join about
// once a minute until the token expires.
const maxFinishFails = 3

// finishRefused: a join failed at join/finish with a 4xx, the fails-th time
// in a row, and that is enough to stop.
func finishRefused(err error, fails int) bool {
	var finish *finishError
	var status *statusError
	return fails >= maxFinishFails && errors.As(err, &finish) && errors.As(err, &status) &&
		status.code >= 400 && status.code < 500
}

// refusedError: the other machine refused the join (the token or the
// proof): trying again won't help.
type refusedError struct{ msg string }

func (e *refusedError) Error() string { return e.msg }

// useToken joins the member a token is for: the first address that answers
// with that member's CA gets the join.
func (m *Manager) useToken(ctx context.Context, p introToken) error {
	if m.isRemoved(p.Name) {
		return &refusedError{p.Name + " was removed from the workspace"}
	}
	if p.Origin != "" && m.isRemoved(p.Origin) {
		return &refusedError{p.Origin + ", which first brought " + p.Name + " in, was removed from the workspace"}
	}
	if x, ok := m.Get(p.Name); ok {
		if x.CA == p.CA && x.Cert != "" {
			return nil // joined meanwhile
		}
		return &refusedError{p.Name + " is linked here already, with another CA"}
	}
	theirCA, err := parseCert([]byte(p.CA))
	if err != nil {
		return &refusedError{"its CA: " + err.Error()}
	}
	proof, err := JoinProof(m.CA, p.Token, m.Name, p.CSR)
	if err != nil {
		return err
	}
	probe := Pinned(theirCA, nil)
	probe.Timeout = 5 * time.Second
	var lastErr error = errors.New("no address to dial")
	for _, addr := range p.Addresses {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			continue
		}
		var ca caAnswer
		if _, err := get(ctx, probe, "https://"+addr+"/node/v1/ca", &ca); err != nil {
			lastErr = err
			continue
		}
		if ca.Name != p.Name {
			lastErr = fmt.Errorf("%s answers as %q", addr, ca.Name)
			continue
		}
		req := joinRequest{Token: p.Token, Proof: proof, Name: m.Name, CSR: p.CSR, CA: string(m.CA.PEM), Port: m.DevicePort}
		_, err := m.joinWith(ctx, addr, ca.Name, theirCA, p.CA, req, []byte(p.Key), p.Addresses, p.By, p.Origin)
		var status *statusError
		var finish *finishError
		if !errors.As(err, &finish) && errors.As(err, &status) && status.code >= 400 && status.code < 500 {
			return &refusedError{err.Error()}
		}
		// A join that didn't finish is tried again with the same request.
		if err == nil {
			m.audit(p.Name, "join", http.StatusOK, "joined, introduced by "+p.By+", scope "+string(devices.NodeJoinScope))
			log.Printf("node: joined %s at %s (introduced by %s)", p.Name, addr, p.By)
		}
		return err
	}
	return lastErr
}

// ---- the member a token is for (M), in ServeJoin --------------------------------------------------

// redeemToken checks a join with a token: the token was given here, for
// this name and CA, the proof is that CA's, and the request is the one the
// token's join started with, if it started. It answers who introduced the
// machine, and who first brought it in when the introducer passed that on.
func (m *Manager) redeemToken(req joinRequest) (by, origin string, err error) {
	h := tokenHash(req.Token)
	m.wmu.Lock()
	defer m.wmu.Unlock()
	f := m.loadIntros()
	for i, t := range f.Issued {
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 {
			continue
		}
		switch {
		case !m.clock().Before(t.Expires):
			return "", "", errors.New("the introduction token expired")
		case t.Name != req.Name:
			return "", "", errors.New("the introduction token is for another machine")
		}
		ca, err := parseCert([]byte(req.CA))
		if err != nil || pki.Fingerprint(ca.Raw) != t.CAFingerprint {
			return "", "", errors.New("the introduction token is for another machine's CA")
		}
		if pki.Verify(ca, pki.PurposeJoinToken, tokenStatement(req.Token, req.Name, req.CSR, req.CA), req.Proof) != nil {
			return "", "", errors.New("the proof with the introduction token isn't from that machine's CA")
		}
		if t.CSR != "" && t.CSR != req.CSR {
			return "", "", errors.New("the introduction token was used already")
		}
		f.Issued[i].CSR = req.CSR
		if err := m.saveIntros(); err != nil {
			return "", "", err
		}
		return t.By, t.Origin, nil
	}
	return "", "", errors.New("the introduction token was used already or is wrong")
}

// spendToken forgets the tokens for a machine once its join finished:
// the one it used, and any other introducer's.
func (m *Manager) spendToken(name string) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	f := m.loadIntros()
	keep := f.Issued[:0]
	for _, t := range f.Issued {
		if t.Name != name {
			keep = append(keep, t)
		}
	}
	f.Issued = keep
	_ = m.saveIntros()
}

// statusError is an answer of another machine that wasn't 2xx.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return e.msg }

// hasToken: a join with a token, not a code.
func (r joinRequest) hasToken() bool { return strings.TrimSpace(r.Token) != "" }

// maxTokensPerName is how many introduction tokens are kept for one machine
// at a time, on either side: introductions sent again make new ones.
const maxTokensPerName = 4

// maxIssued is how many introduction tokens a machine keeps out at once,
// for every name together.
const maxIssued = maxTokensPerName * workspace.MaxMembers

// keepNewest keeps the newest n tokens issued for name (and every other
// name's), and no more than maxIssued in all: the oldest go first.
func keepNewest(ts []issued, name string, n int) []issued {
	ts = keepNewestFor(ts, name, n)
	if extra := len(ts) - maxIssued; extra > 0 {
		ts = append(ts[:0], ts[extra:]...)
	}
	return ts
}

func keepNewestFor(ts []issued, name string, n int) []issued {
	count := 0
	for i := len(ts) - 1; i >= 0; i-- {
		if ts[i].Name != name {
			continue
		}
		if count++; count > n {
			ts = append(ts[:i], ts[i+1:]...)
		}
	}
	return ts
}

// keepNewestPending is keepNewest for the tokens held to join name.
func keepNewestPending(ps []introToken, name string, n int) []introToken {
	count := 0
	for i := len(ps) - 1; i >= 0; i-- {
		if ps[i].Name != name {
			continue
		}
		if count++; count > n {
			ps = append(ps[:i], ps[i+1:]...)
		}
	}
	return ps
}

// introducerOf is every member that introduced name here: the one recorded
// when it was linked with a token, and those whose tokens for it wait.
func (m *Manager) introducerOf(name string) []string {
	var out []string
	if x, ok := m.Get(name); ok && x.IntroducedBy != "" {
		out = append(out, x.IntroducedBy)
	}
	m.wmu.Lock()
	defer m.wmu.Unlock()
	for _, t := range m.loadIntros().Issued {
		if t.Name == name {
			out = append(out, t.By)
		}
	}
	return out
}
