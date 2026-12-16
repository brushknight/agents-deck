//go:build !windows

package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
	"github.com/brushknight/agents-deck/backend/internal/link"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// freeAddr is a free port on 127.0.0.1.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// get answers one request, or fails the test: its status and body.
func get(t *testing.T, c *http.Client, url string) (int, string) {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// The app as serve runs it, on a real deck (the daemon, on a tmux server of
// the test's own, watching no other apps) and on a demo deck, each in a
// data folder of its own with a file keystore, never the login Keychain:
// New wires it, Run starts it and every listener answers; a stop ends
// Run, and the stop goes in order: the stop begins, the listeners are shut
// and the background work has ended before the modules' own stops run, and
// the state is saved after those. Nothing it started is left running and
// the socket is gone.
func TestAppStartsAndStops(t *testing.T) {
	for _, demo := range []bool{false, true} {
		name := "real"
		if demo {
			name = "demo"
		}
		t.Run(name, func(t *testing.T) { startAndStop(t, demo) })
	}
}

func startAndStop(t *testing.T, demo bool) {
	data := t.TempDir()
	t.Setenv("AGENTSTERM_HOME", data)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AGENTSTERM_SOCK", "")
	t.Setenv("AGENTS_DECK_TELEGRAM_API", "")
	// A real deck reads the releases (what's new, the boards' firmware):
	// here from a stand-in that has none, never from the internet.
	var asked sync.Map
	rel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.Path, true)
		w.Header().Set("Connection", "close")
		http.NotFound(w, r)
	}))
	t.Cleanup(rel.Close)
	t.Setenv("AGENTS_DECK_BASE_URL", rel.URL)
	t.Cleanup(func() {
		asked.Range(func(k, _ any) bool { t.Logf("asked the releases for %s", k); return true })
	})
	tmuxtest.Own(t, "ap")
	limitHit, peerMessage := claude.LimitHit, claude.PeerMessage // a deck's daemon sets both
	t.Cleanup(func() { claude.LimitHit, claude.PeerMessage = limitHit, peerMessage })
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	log.SetOutput(io.Discard)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var steps []string
	step := func(s string) { mu.Lock(); steps = append(steps, s); mu.Unlock() }
	before := runtime.NumGoroutine()
	cfg := Config{Demo: demo, Still: true, Version: "0.0.0-test", Host: "made-up.local", Self: "agentctl",
		LocalAddr: freeAddr(t), DeviceAddr: freeAddr(t), Keystore: pki.FileKeystore{Dir: filepath.Join(data, "test-keys")},
		LinkPorts: func() []link.PortConfig { return nil }, OnAway: func() string { return "" },
		LANIPs: func() []string { return []string{"192.0.2.10"} }, Stopping: func() { step("stopping") }}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if (a.agents.Local == nil) != demo || (a.agents.Fleet != nil) != demo {
		t.Fatalf("demo %v: the daemon %T, the fleet %v", demo, a.agents.Local, a.agents.Fleet != nil)
	}
	if a.web.Server.AgentCalls == nil {
		t.Error("the server has no calls for another machine's agents")
	}
	if (a.web.Server.Node != nil) == demo {
		t.Errorf("demo %v: other machines %v", demo, a.web.Server.Node != nil)
	}
	unix := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", paths.Socket())
		}}}
	// The modules' stops run once the listeners are shut and every job has
	// ended, before the state is saved: an agent added here is in the save.
	a.onStop(func() {
		if _, err := unix.Get("http://agentd/v1/state"); err == nil {
			step("the unix socket still answers")
		}
		a.agents.Store.Add(&store.Entry{A: model.Agent{ID: "s4v3d1", Title: "made-up last", Status: model.Idle}})
		step("modules stop")
	})

	sig, stop, done := make(chan os.Signal, 1), make(chan struct{}), make(chan error, 1)
	go func() { done <- a.Run(sig, stop) }()
	for i := 0; ; i++ {
		if resp, err := unix.Get("http://agentd/v1/state"); err == nil {
			resp.Body.Close()
			break
		} else if i == 100 {
			t.Fatalf("the unix socket didn't come up: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, body := get(t, unix, "http://agentd/v1/state"); code != http.StatusOK || !strings.Contains(body, `"agents"`) {
		t.Errorf("unix socket GET /v1/state: %d %.200s", code, body)
	}
	// The management API is on the socket: the admin module set it before
	// the listeners were built.
	if code, _ := get(t, unix, "http://agentd/admin/v1/system"); code != http.StatusOK {
		t.Errorf("unix socket GET /admin/v1/system: %d", code)
	}
	web := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	if code, _ := get(t, web, "http://"+cfg.LocalAddr+"/v1/state"); code != http.StatusUnauthorized {
		t.Errorf("dashboard GET /v1/state without the session: %d", code)
	}
	if code, _ := get(t, web, "http://"+cfg.LocalAddr+"/"); code != http.StatusOK {
		t.Errorf("dashboard GET /: %d", code)
	}
	// A login code from the socket (agentctl web) signs the dashboard in:
	// both listeners share the codes.
	resp, err := unix.Post("http://agentd/local/login-code", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var lc struct{ Code string }
	err = json.NewDecoder(resp.Body).Decode(&lc)
	resp.Body.Close()
	if err != nil || lc.Code == "" {
		t.Fatalf("POST /local/login-code: %v %q", err, lc.Code)
	}
	jar, _ := cookiejar.New(nil)
	signedIn := &http.Client{Timeout: 3 * time.Second, Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}}
	if code, _ := get(t, signedIn, "http://"+cfg.LocalAddr+"/login?code="+lc.Code); code != http.StatusOK {
		t.Errorf("dashboard GET /login with the socket's code: %d", code)
	}
	if code, body := get(t, signedIn, "http://"+cfg.LocalAddr+"/v1/state"); code != http.StatusOK || !strings.Contains(body, `"agents"`) {
		t.Errorf("dashboard GET /v1/state signed in: %d %.200s", code, body)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(a.web.Server.CA.PEM)
	dev := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}}}
	if code, _ := get(t, dev, "https://"+cfg.DeviceAddr+"/v1/state"); code != http.StatusUnauthorized {
		t.Errorf("device listener GET /v1/state without a certificate: %d", code)
	}
	for _, c := range []*http.Client{unix, web, signedIn, dev} {
		c.CloseIdleConnections() // the test's own connections (HTTP/2 to the device listener keeps one)
	}

	if demo {
		sig <- syscall.SIGTERM
	} else {
		close(stop)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run didn't return 20s after the stop")
	}
	mu.Lock()
	got := strings.Join(steps, ", ")
	mu.Unlock()
	if got != "stopping, modules stop" {
		t.Errorf("the stop went %q", got)
	}
	if _, err := os.Stat(paths.Socket()); !os.IsNotExist(err) {
		t.Errorf("the socket is still there: %v", err)
	}
	if !demo {
		if b, _ := os.ReadFile(paths.Agents()); !strings.Contains(string(b), "s4v3d1") {
			t.Errorf("the state was saved before the modules stopped: %s", b)
		}
	} else if _, err := os.Stat(paths.Agents()); !os.IsNotExist(err) {
		t.Errorf("a demo deck wrote agents.json: %v", err)
	}
	if !demo {
		// A real deck's store saver ends with the process, as it always has
		// (a demo's ends with the app's stop): end it here.
		a.agents.Store.Close()
	}
	var now int
	for range 50 {
		if now = runtime.NumGoroutine(); now <= before {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	buf := make([]byte, 1<<20)
	t.Errorf("%d goroutines before New, %d after Run returned:\n%s", before, now, buf[:runtime.Stack(buf, true)])
}
