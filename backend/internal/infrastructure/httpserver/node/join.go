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
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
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
	Code string `json:"code"` // the code's secret
	Name string `json:"name"` // the joining machine
	CSR  string `json:"csr"`  // for a certificate from this machine's CA
	CA   string `json:"ca"`   // the joining machine's CA
	Port string `json:"port"` // its device listener's port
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
	// Started is when its service started, in Unix milliseconds: a new
	// value says it restarted (perhaps on another version), so what this
	// machine held back from it is tried again at once (feed.go). Absent
	// from older versions.
	Started int64 `json:"started,omitempty"`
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
	if !m.redeem(req.Code) {
		time.Sleep(300 * time.Millisecond) // slow down guessing
		m.audit(req.Name, "join", http.StatusUnauthorized, "code expired, used or wrong")
		writeErr(w, http.StatusUnauthorized, "the join code expired, was used already or is wrong: run `agentctl machines invite` again")
		return
	}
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
	cert, certPEM, err := m.CA.SignCSR(req.Name, []byte(req.CSR))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := m.Devices.AddNode(req.Name, devices.NodeJoinScope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw)); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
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
	m.pending[req.Name] = pendingKey{keyPEM: keyPEM, expires: m.clock().Add(JoinCodeTTL)}
	m.mu.Unlock()
	if err := m.put(Machine{Name: req.Name, Address: net.JoinHostPort(host, port), CA: req.CA,
		CAFingerprint: pki.Fingerprint(theirCA.Raw), Key: string(keyPEM), Joined: m.clock().UTC()}); err != nil {
		// Not joined: the device goes again, so a try later isn't refused
		// for a name already taken.
		_ = m.Devices.Remove(req.Name)
		m.mu.Lock()
		delete(m.pending, req.Name)
		m.mu.Unlock()
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	m.audit(req.Name, "join", http.StatusOK, "scope "+string(devices.NodeJoinScope))
	log.Printf("node: %s joined (scope %s)", req.Name, devices.NodeJoinScope)
	writeJSON(w, http.StatusOK, joinAnswer{Name: m.Name, Cert: string(certPEM), CSR: string(csrPEM)})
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
	x.Cert = b.Cert
	if err := m.put(x); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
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

const (
	leaveRemoved = "removed" // the caller removed this machine
	leaveLeft    = "left"    // the caller left the workspace
)

// ServeLeave: POST /node/v1/leave: the calling machine removed this one, or
// left; it is forgotten here too. Removed, this machine's shared feed
// starts over (ResetFeed); when the caller left, it stays.
func (m *Manager) ServeLeave(w http.ResponseWriter, r *http.Request, d devices.Device) {
	var b leaveBody
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) // an older machine sends {}
	why := "left the workspace (told by " + d.Name + ")"
	if b.Why == leaveRemoved {
		why = "removed this machine from the workspace"
	}
	if err := m.forget(d.Name, why); err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if b.Why == leaveRemoved {
		_ = m.ResetFeed(feed.ResetRemoved, d.Name+" removed this machine from its workspace")
	}
	w.WriteHeader(http.StatusNoContent)
}

// forget takes a machine out here: its device first (its certificate stops
// working at once), then its entry in machines.json. An entry that can't be
// dropped now (machines.json can't be read or written) is the error: the
// machine no longer has any rights here, and forgetting it again clears it.
func (m *Manager) forget(name, why string) error {
	_ = m.Devices.Remove(name)
	if err := m.drop(name); err != nil {
		m.audit(name, "remove", http.StatusInternalServerError, why+"; still in machines.json: "+err.Error())
		log.Printf("node: %s %s, but it is still in machines.json: %v", name, why, briefErr(err))
		return fmt.Errorf("%s's certificate no longer works here, but it is still listed: %w", name, err)
	}
	m.forgetRemote(name)
	m.cutStreams(name, name+" is no longer in the workspace")
	m.audit(name, "remove", http.StatusOK, why)
	log.Printf("node: %s %s", name, why)
	return nil
}

// ---- the joining machine's side -----------------------------------------------------------------

// Join joins the workspace of the machine at address with a code it made.
func (m *Manager) Join(ctx context.Context, address, code string) (Machine, error) {
	secret, fp, err := parseCode(code)
	if err != nil {
		return Machine{}, err
	}
	addr := address
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), DefaultPort)
	}
	base := "https://" + addr

	if devices.Reserved(m.Name) {
		return Machine{}, errorf("this machine is called %q, a name kept for the deck itself: set another machineName in config.json (its projects' folders, links and map tiles move to the new name at the restart), restart and join again", m.Name)
	}

	// 1. Its CA, checked against the code; its listener must be signed by it.
	var ca caAnswer
	probe := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, // checked below against the code
	}}}
	resp, err := get(ctx, probe, base+"/node/v1/ca", &ca)
	if err != nil {
		return Machine{}, fmt.Errorf("can't reach %s: %w", addr, err)
	}
	theirCA, err := parseCert([]byte(ca.CA))
	if err != nil {
		return Machine{}, fmt.Errorf("%s sent no CA: %w", addr, err)
	}
	if caShort(theirCA.Raw) != fp {
		return Machine{}, errorf("%s isn't the machine that made this code (its CA fingerprint differs): check the address", addr)
	}
	if resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 || resp.TLS.PeerCertificates[0].CheckSignatureFrom(theirCA) != nil {
		return Machine{}, errorf("%s answers with a certificate its CA didn't sign: not joining", addr)
	}
	if devices.Reserved(ca.Name) { // before the code is sent: it stays good, and nothing is added on either side
		return Machine{}, errorf("%s is called %q, a name kept for the deck itself: set another machineName in its config.json (its folders, links and map tiles move with it), restart it and make a new code", addr, ca.Name)
	}
	if ca.Name == m.Name {
		return Machine{}, errorf("%s has this machine's name, %q: give one of them another name (machineName in config.json, then restart it: its folders, links and map tiles move to the new name)", addr, m.Name)
	}

	// 2. Join with the code.
	keyPEM, csrPEM, err := newKeyAndCSR(m.Name)
	if err != nil {
		return Machine{}, err
	}
	var ans joinAnswer
	if _, err := post(ctx, Pinned(theirCA, nil), base+"/node/v1/join", joinRequest{
		Code: secret, Name: m.Name, CSR: string(csrPEM), CA: string(m.CA.PEM), Port: m.DevicePort,
	}, &ans); err != nil {
		return Machine{}, err
	}
	if ans.Name != ca.Name {
		return Machine{}, errorf("%s answered as %q, then as %q: not joining", addr, ca.Name, ans.Name)
	}

	// 3. Its certificate here, and how to reach it.
	cert, certPEM, err := m.CA.SignCSR(ans.Name, []byte(ans.CSR))
	if err != nil {
		return Machine{}, fmt.Errorf("%s's certificate request: %w", ans.Name, err)
	}
	if err := m.Devices.AddNode(ans.Name, devices.NodeJoinScope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw)); err != nil {
		return Machine{}, err
	}
	x := Machine{Name: ans.Name, Address: addr, CA: ca.CA, CAFingerprint: pki.Fingerprint(theirCA.Raw),
		Cert: ans.Cert, Key: string(keyPEM), Joined: m.clock().UTC()}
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
		_ = m.forget(x.Name, "join didn't finish: "+err.Error())
		return Machine{}, fmt.Errorf("joining %s didn't finish: %w", x.Name, err)
	}
	m.audit(x.Name, "join", http.StatusOK, "joined its workspace, scope "+string(devices.NodeJoinScope))
	log.Printf("node: joined %s at %s", x.Name, addr)
	return x, nil
}

// Remove takes a machine out of the workspace here and tells it, when it can
// be reached, so it forgets this one too.
func (m *Manager) Remove(ctx context.Context, name string) (told bool, err error) {
	return m.remove(ctx, name, leaveRemoved)
}

func (m *Manager) remove(ctx context.Context, name, why string) (told bool, err error) {
	x, ok := m.Get(name)
	if !ok {
		return false, fmt.Errorf("no machine called %q: agentctl machines lists them", name)
	}
	if c, err := m.Client(x); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err = post(cctx, c, "https://"+x.Address+"/node/v1/leave", leaveBody{Why: why}, nil)
		cancel()
		told = err == nil
	}
	return told, m.forget(name, "removed here")
}

// Leave takes this machine out of the workspace: every machine is told,
// when it can be reached, and forgotten here; then this machine's shared
// feed starts over (ResetFeed).
func (m *Manager) Leave(ctx context.Context) (names []string, err error) {
	for _, x := range m.List() {
		if _, err := m.remove(ctx, x.Name, leaveLeft); err != nil {
			return names, err
		}
		names = append(names, x.Name)
	}
	_ = m.ResetFeed(feed.ResetLeft, "left the workspace")
	return names, nil
}

// Client calls a machine: its listener is checked against its CA (pinned,
// not its host name, which may differ from the address used), and this
// machine shows the certificate it holds there.
func (m *Manager) Client(x Machine) (*http.Client, error) {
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
	return &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{TLSClientConfig: pinnedTLS(ca, certs)}}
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
			if err := leaf.CheckSignatureFrom(ca); err != nil {
				return errors.New("the server's certificate isn't from the machine's CA")
			}
			if now := time.Now(); now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return errors.New("the server's certificate has expired")
			}
			return nil
		},
	}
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
		return resp, errors.New(e.Error)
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
