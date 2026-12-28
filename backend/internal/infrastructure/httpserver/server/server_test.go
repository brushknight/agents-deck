package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/hats"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

type fakeCtl struct{ answered string }

func (f *fakeCtl) Answer(id, p, k string) error {
	if id != "a1" {
		return apperrors.ErrAgentNotFound
	}
	if p != "p1" {
		return apperrors.ErrStalePrompt
	}
	f.answered = k
	return nil
}
func (f *fakeCtl) Focus(string) error     { return nil }
func (f *fakeCtl) Interrupt(string) error { return nil }
func (f *fakeCtl) Dismiss(string) error   { return nil }
func (f *fakeCtl) Resume(string) error    { return nil }

// testCerts: the device certificates newTestServer pairs, by name.
var testCerts = map[string]tls.Certificate{}

// newTestServer pairs three devices: "viewer" (view), "panel" (act) and
// "boss" (admin), plus "gone", revoked.
func newTestServer() (*Server, *fakeCtl) {
	st := store.New(nil, "test", "0")
	st.Add(&sessions.Entry{A: model.Agent{ID: "a1", Title: "one", Status: model.Idle}})
	ctl := &fakeCtl{}
	dir, _ := os.MkdirTemp("", "deck-server-test")
	ca, err := pki.LoadOrCreateCA(filepath.Join(dir, "ca.pem"), pki.FileKeystore{Dir: filepath.Join(dir, "keys")}, "test")
	if err != nil {
		panic(err)
	}
	reg := &devices.Registry{Path: filepath.Join(dir, "devices.json"), Files: filestore.JSON{}}
	for name, scope := range map[string]access.Scope{"viewer": access.View, "panel": access.Act, "boss": access.Admin, "gone": access.Admin} {
		cert, certPEM, keyPEM, err := ca.NewDeviceKey(name)
		if err != nil {
			panic(err)
		}
		_ = reg.AddNetwork(name, scope, pki.SerialHex(cert), pki.Fingerprint(cert.Raw))
		testCerts[name], _ = tls.X509KeyPair(certPEM, keyPEM)
	}
	_ = reg.Revoke("gone")
	return &Server{Store: st, Ctl: ctl, Static: fstest.MapFS{"settings.html": {Data: []byte("hi")}},
		WebSessions: httpserver.SessionsWith("websession", webKey), LocalAddr: "127.0.0.1:7340", CA: ca, Devices: reg,
		Audit: &devices.Audit{Path: filepath.Join(dir, "audit.log")}, AgentCalls: httpserver.AgentCalls}, ctl
}

// do runs one request; a "Device" header makes it come from that paired
// device's verified certificate (what the TLS layer hands the handler).
// The dashboard session of the test server: its cookie and its page key.
const (
	webCookie = "agentsterm_session_7340=websession"
	webKey    = "pagekey"
)

// do sends one request. One with a Cookie header is the dashboard's own
// page, which sends its key too; give "X-Deck-Key": "" to leave it out.
func do(h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "127.0.0.1:7340"
	if _, ok := hdr["Cookie"]; ok {
		r.Header.Set(httpserver.KeyHeader, webKey)
	}
	for k, v := range hdr {
		switch k {
		case "Host":
			r.Host = v
		case "Device":
			leaf, _ := x509.ParseCertificate(testCerts[v].Certificate[0])
			r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{leaf}}}
		default:
			r.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestDeviceAuth(t *testing.T) {
	s, ctl := newTestServer()
	h := s.DeviceHandler()
	if c := do(h, "GET", "/v1/state", "", nil).Code; c != 401 {
		t.Errorf("no certificate: %d", c)
	}
	if c := do(h, "GET", "/v1/state", "", map[string]string{"Device": "gone"}).Code; c != 401 {
		t.Errorf("revoked device: %d", c)
	}
	auth := map[string]string{"Device": "panel"}
	if c := do(h, "GET", "/v1/state", "", auth).Code; c != 200 {
		t.Errorf("paired device: %d", c)
	}
	if c := do(h, "GET", "/settings.html", "", auth).Code; c != 404 {
		t.Errorf("device listener must not serve the web UI: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/a1/answer", `{"promptId":"p1","key":"2"}`, auth).Code; c != 204 || ctl.answered != "2" {
		t.Errorf("answer: %d %q", c, ctl.answered)
	}
	if c := do(h, "POST", "/v1/agents/a1/answer", `{"promptId":"old","key":"2"}`, auth).Code; c != 409 {
		t.Errorf("stale: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/zz/answer", `{"promptId":"p1","key":"2"}`, auth).Code; c != 404 {
		t.Errorf("unknown agent: %d", c)
	}
	// Scopes: view reads only; act can't dismiss; admin can.
	view := map[string]string{"Device": "viewer"}
	if c := do(h, "GET", "/v1/state", "", view).Code; c != 200 {
		t.Errorf("view reads: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/a1/focus", "", view).Code; c != 403 {
		t.Errorf("view acts: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/a1/dismiss", "", auth).Code; c != 403 {
		t.Errorf("act dismisses: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/a1/dismiss", "", map[string]string{"Device": "boss"}).Code; c != 204 {
		t.Errorf("admin dismisses: %d", c)
	}
	// Every action is in the audit log under the device's name.
	b, _ := os.ReadFile(s.Audit.Path)
	if !strings.Contains(string(b), `"device":"boss","action":"POST /v1/agents/a1/dismiss","status":204`) {
		t.Errorf("audit log: %s", b)
	}
}

func TestLocalGuards(t *testing.T) {
	s, _ := newTestServer()
	h := s.LocalHandler()
	if c := do(h, "GET", "/", "", map[string]string{"Host": "evil.example:7340"}).Code; c != 421 {
		t.Errorf("rebinding host: %d", c)
	}
	if c := do(h, "GET", "/v1/state", "", nil).Code; c != 401 {
		t.Errorf("no cookie: %d", c)
	}
	cookie := map[string]string{"Cookie": webCookie}
	if c := do(h, "GET", "/v1/state", "", cookie).Code; c != 200 {
		t.Errorf("cookie: %d", c)
	}
	post := map[string]string{"Cookie": webCookie, "Origin": "https://evil.example"}
	if c := do(h, "POST", "/v1/agents/a1/focus", "", post).Code; c != 403 {
		t.Errorf("cross-origin post: %d", c)
	}
	post["Origin"] = "http://127.0.0.1:7340"
	if c := do(h, "POST", "/v1/agents/a1/focus", "", post).Code; c != 204 {
		t.Errorf("same-origin post: %d", c)
	}
	w := do(h, "GET", "/", "", nil)
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Errorf("security headers missing: %v", w.Header())
	}
}

func TestLoginCodeOneTime(t *testing.T) {
	s, _ := newTestServer()
	h := s.LocalHandler()
	code := handlersOf(s).logins.Issue()
	post := func() *httptest.ResponseRecorder {
		return do(h, "POST", "/session", `{"code":"`+code+`"}`, map[string]string{"Origin": "http://127.0.0.1:7340"})
	}
	w := post()
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Set-Cookie"), "HttpOnly") ||
		!strings.Contains(w.Header().Get("Set-Cookie"), "SameSite=Strict") {
		t.Fatalf("login: %d %q", w.Code, w.Header().Get("Set-Cookie"))
	}
	if w := post(); w.Code != 401 || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("reused code: %d", w.Code)
	}
}

func TestEventsStream(t *testing.T) {
	s, _ := newTestServer()
	srv, client := tlsServer(t, s, "panel")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/v1/events", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rd := bufio.NewReader(resp.Body)
	readEvent := func() string {
		var data string
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, "data: ") {
				data = line
			}
			if line == "\n" && data != "" {
				return data
			}
		}
	}
	if first := readEvent(); !strings.Contains(first, `"title":"one"`) {
		t.Fatalf("first event: %s", first)
	}
	s.Store.Update("a1", func(e *sessions.Entry) bool { e.A.Title = "renamed"; return true })
	if next := readEvent(); !strings.Contains(next, `"title":"renamed"`) {
		t.Fatalf("change event: %s", next)
	}
}

func TestOrder(t *testing.T) {
	s, _ := newTestServer()
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "a2", Title: "two"}})
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "a3", Title: "three"}})
	h := s.DeviceHandler()
	auth := map[string]string{"Device": "panel"}
	if c := do(h, "POST", "/v1/order", `{"ids":["a3","zz","a1"]}`, auth).Code; c != 204 {
		t.Fatalf("order: %d", c)
	}
	got := []string{}
	for _, a := range s.DeckModel().Snapshot().Agents {
		got = append(got, a.ID)
	}
	if strings.Join(got, ",") != "a3,a1,a2" {
		t.Fatalf("order = %v", got)
	}
	if c := do(h, "POST", "/v1/order", `{"ids":[]}`, auth).Code; c != 400 {
		t.Errorf("empty order: %d", c)
	}
}

func TestMoveToFreeSlot(t *testing.T) {
	s, _ := newTestServer()
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "a2", Title: "two"}})
	h := s.DeviceHandler()
	auth := map[string]string{"Device": "panel"}
	slots := func() map[string]int {
		m := map[string]int{}
		for _, a := range s.DeckModel().Snapshot().Agents {
			m[a.ID] = a.Slot
		}
		return m
	}
	if c := do(h, "POST", "/v1/agents/a1/move", `{"slot":9}`, auth).Code; c != 204 {
		t.Fatalf("move: %d", c)
	}
	if got := slots(); got["a1"] != 9 || got["a2"] != 1 {
		t.Fatalf("free spot: %v", got)
	}
	if c := do(h, "POST", "/v1/agents/a2/move", `{"slot":9}`, auth).Code; c != 204 {
		t.Fatalf("move: %d", c)
	}
	if got := slots(); got["a2"] != 9 || got["a1"] != 1 {
		t.Fatalf("taken spot should swap: %v", got)
	}
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "a3", Title: "three"}})
	if got := slots(); got["a3"] != 0 {
		t.Fatalf("new agents take the first free spot: %v", got)
	}
	for _, body := range []string{`{}`, `{"slot":-1}`, `{"slot":256}`} {
		if c := do(h, "POST", "/v1/agents/a1/move", body, auth).Code; c != 400 {
			t.Errorf("%s: %d", body, c)
		}
	}
	if c := do(h, "POST", "/v1/agents/zz/move", `{"slot":3}`, auth).Code; c != 404 {
		t.Errorf("unknown: %d", c)
	}
}

func TestMoveAttention(t *testing.T) {
	s, _ := newTestServer()
	for _, id := range []string{"r1", "r2"} {
		s.Store.Add(&sessions.Entry{A: model.Agent{ID: id, Status: model.Running}})
	}
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "i1", Status: model.Idle}})
	h := s.DeviceHandler()
	auth := map[string]string{"Device": "panel"}
	spot := func(id string) int { e, _ := s.Store.Get(id); return e.A.AttentionSlot }
	if spot("r1") != 1 || spot("r2") != 2 || spot("i1") != 0 {
		t.Fatalf("spots: %d %d %d", spot("r1"), spot("r2"), spot("i1"))
	}
	if c := do(h, "POST", "/v1/agents/r1/attention", `{"slot":12}`, auth).Code; c != 204 {
		t.Fatalf("move: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/r2/attention", `{"slot":12}`, auth).Code; c != 204 {
		t.Fatalf("move: %d", c)
	}
	if spot("r2") != 12 || spot("r1") != 2 {
		t.Fatalf("taken spot should swap: r1 %d r2 %d", spot("r1"), spot("r2"))
	}
	var st model.State
	if err := json.Unmarshal(do(h, "GET", "/v1/state", "", auth).Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	for _, a := range st.Agents {
		if a.ID == "r2" && a.AttentionSlot != 12 {
			t.Fatalf("/v1/state attentionSlot %d", a.AttentionSlot)
		}
	}
	for _, body := range []string{`{}`, `{"slot":0}`, `{"slot":17}`} {
		if c := do(h, "POST", "/v1/agents/r1/attention", body, auth).Code; c != 400 {
			t.Errorf("%s: %d", body, c)
		}
	}
	if c := do(h, "POST", "/v1/agents/zz/attention", `{"slot":3}`, auth).Code; c != 404 {
		t.Errorf("unknown: %d", c)
	}
	if c := do(h, "POST", "/v1/agents/i1/attention", `{"slot":3}`, auth).Code; c != 409 {
		t.Errorf("not on the grid: %d", c)
	}
}

func TestHatEndpoints(t *testing.T) {
	s, _ := newTestServer()
	dir := t.TempDir()
	s.Hats = &hats.Book{Path: filepath.Join(dir, "config.json")}
	s.DeckModel().Hats = readdeck.HatFunc(s.Hats.For)
	s.Store.Update("a1", func(e *sessions.Entry) bool { e.A.Cwd = "/Users/sam/dev/app"; return true })
	h := s.DeviceHandler()
	auth := map[string]string{"Device": "panel"}
	hatOf := func() *model.Hat {
		for _, a := range s.DeckModel().Snapshot().Agents {
			if a.ID == "a1" {
				return a.Hat
			}
		}
		return nil
	}
	if got := hatOf(); got == nil || !got.Auto {
		t.Fatalf("automatic hat in the state: %+v", got)
	}
	if c := do(h, "POST", "/v1/agents/a1/hat", `{"shape":"top hat","color":"purple"}`, auth).Code; c != 204 {
		t.Fatalf("set: %d", c)
	}
	if got := hatOf(); got.Shape != "top hat" || got.Color != "purple" || got.Auto {
		t.Fatalf("chosen: %+v", got)
	}
	if c := do(h, "POST", "/v1/agents/a1/hat", `{"shape":"sombrero"}`, auth).Code; c != 400 {
		t.Fatalf("unknown shape: %d", c)
	}
	if c := do(h, "POST", "/v1/hats", `{"folder":"/Users/sam/dev/app","auto":true}`, auth).Code; c != 204 {
		t.Fatalf("auto by folder: %d", c)
	}
	if got := hatOf(); !got.Auto {
		t.Fatalf("back to auto: %+v", got)
	}
	if c := do(h, "POST", "/v1/agents/zz/hat", `{"auto":true}`, auth).Code; c != 404 {
		t.Fatalf("unknown agent: %d", c)
	}
}

// Every answer over the socket says the service's version (agentctl notes a
// difference with its own).
func TestSocketAnswersCarryTheVersion(t *testing.T) {
	s := &Server{Store: store.New(nil, "test", "0.5.0")}
	w := do(s.UnixHandler(nil), "GET", "/v1/state", "", nil)
	if got := w.Header().Get(local.VersionHeader); got != "0.5.0" {
		t.Fatalf("%s: %q", local.VersionHeader, got)
	}
}
