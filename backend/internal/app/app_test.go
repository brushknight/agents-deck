//go:build !windows

package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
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

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmuxtest"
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

// isolate gives the test a deck of its own: a data folder and a home, a
// stand-in for the releases, a tmux server whose socket sits in a folder of
// the test's own. It returns the data folder.
func isolate(t *testing.T) string {
	t.Helper()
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
	// The tmux socket in a folder of the test's own, never the user's tmux
	// folder. A short one from os.MkdirTemp: the data folder's path is too
	// long for a socket on macOS.
	tmuxDir, err := os.MkdirTemp("", "ap")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmuxDir) }) // after the server ends (Own's cleanup runs first)
	t.Setenv("TMUX_TMPDIR", tmuxDir)
	tmuxtest.Own(t, "ap")
	limitHit, peerMessage := claude.LimitHit, claude.PeerMessage // a deck's daemon sets both
	t.Cleanup(func() { claude.LimitHit, claude.PeerMessage = limitHit, peerMessage })
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	log.SetOutput(io.Discard)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	return data
}

func startAndStop(t *testing.T, demo bool) {
	data := isolate(t)
	var mu sync.Mutex
	var steps []string
	step := func(s string) { mu.Lock(); steps = append(steps, s); mu.Unlock() }
	before := runtime.NumGoroutine()
	cfg := Config{Demo: demo, Still: true, Version: "0.0.0-test", Host: "made-up.local", Self: "agentctl",
		LocalAddr: freeAddr(t), DeviceAddr: freeAddr(t), Keystore: pki.FileKeystore{Dir: filepath.Join(data, "test-keys")},
		LinkPorts: func() []boardlink.PortConfig { return nil }, OnAway: func() string { return "" },
		LANIPs: func() []string { return []string{"192.0.2.10"} }, Stopping: func() { step("stopping") }}
	var edits []string
	cfg.EditConfig = func(e local.ConfigEdit) (string, error) {
		mu.Lock()
		edits = append(edits, e.Op+" "+e.Key+"="+e.Value)
		mu.Unlock()
		return "set " + e.Key, nil
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if (a.agents.Local == nil) != demo || (a.agents.Fleet != nil) != demo {
		t.Fatalf("demo %v: the daemon %T, the fleet %v", demo, a.agents.Local, a.agents.Fleet != nil)
	}
	// Wi-Fi passwords and bot tokens: a real deck keeps them in the OS
	// secret store (Config.Keystore); a demo in a file keystore of its own,
	// never the one it was given.
	if demo {
		own := pki.FileKeystore{Dir: filepath.Join(data, "keys")}
		if a.link.WifiStore != own || a.link.WifiDefault.Store != own {
			t.Errorf("a demo keeps its Wi-Fi password in %v and %v, not its own %v", a.link.WifiStore, a.link.WifiDefault.Store, own)
		}
	} else if a.link.WifiStore != cfg.Keystore || a.link.WifiDefault.Store != cfg.Keystore {
		t.Errorf("a real deck keeps its Wi-Fi password in %v and %v, not the secret store", a.link.WifiStore, a.link.WifiDefault.Store)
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
		a.agents.Store.Add(&sessions.Entry{A: model.Agent{ID: "s4v3d1", Title: "made-up last", Status: model.Idle}})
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
	// agentctl set: a config edit on the socket goes to Config.EditConfig on
	// a real deck; a demo deck refuses it.
	resp, err := unix.Post("http://agentd/local/config", "application/json", strings.NewReader(`{"op":"set","key":"made-up","value":"1"}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	mu.Lock()
	got := strings.Join(edits, ", ")
	mu.Unlock()
	if want := http.StatusOK; demo {
		if resp.StatusCode != http.StatusBadRequest || got != "" {
			t.Errorf("demo POST /local/config: %d %s, edits %q", resp.StatusCode, b, got)
		}
	} else if resp.StatusCode != want || !strings.Contains(string(b), "set made-up") || got != "set made-up=1" {
		t.Errorf("POST /local/config: %d %s, edits %q", resp.StatusCode, b, got)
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
	resp, err = unix.Post("http://agentd/local/login-code", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	var lc struct{ Code string }
	err = json.NewDecoder(resp.Body).Decode(&lc)
	resp.Body.Close()
	if err != nil || lc.Code == "" {
		t.Fatalf("POST /local/login-code: %v %q", err, lc.Code)
	}
	// The login link's page trades the code for a session: a cookie, and a
	// page key that goes with every request. The cookie alone opens nothing.
	jar, _ := cookiejar.New(nil)
	signedIn := &http.Client{Timeout: 3 * time.Second, Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}}
	if code, _ := get(t, signedIn, "http://"+cfg.LocalAddr+"/login?code="+lc.Code); code != http.StatusOK {
		t.Errorf("dashboard GET /login with the socket's code: %d", code)
	}
	login, _ := http.NewRequest("POST", "http://"+cfg.LocalAddr+"/session", strings.NewReader(`{"code":"`+lc.Code+`"}`))
	login.Header.Set("Origin", "http://"+cfg.LocalAddr)
	resp, err = signedIn.Do(login)
	if err != nil {
		t.Fatal(err)
	}
	var session struct{ Key string }
	err = json.NewDecoder(resp.Body).Decode(&session)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || session.Key == "" {
		t.Fatalf("dashboard POST /session with the socket's code: %d %v", resp.StatusCode, err)
	}
	if code, _ := get(t, signedIn, "http://"+cfg.LocalAddr+"/v1/state"); code != http.StatusUnauthorized {
		t.Errorf("dashboard GET /v1/state with the cookie alone: %d", code)
	}
	state, _ := http.NewRequest("GET", "http://"+cfg.LocalAddr+"/v1/state", nil)
	state.Header.Set(httpserver.KeyHeader, session.Key)
	resp, err = signedIn.Do(state)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"agents"`) {
		t.Errorf("dashboard GET /v1/state signed in: %d %.200s", resp.StatusCode, body)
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
	got = strings.Join(steps, ", ")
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

// failingKeystore refuses everything: the certificate authority can't load.
type failingKeystore struct{}

func (failingKeystore) Load(string) ([]byte, error) {
	return nil, errors.New("made-up keystore failure")
}
func (failingKeystore) Save(string, []byte) error { return errors.New("made-up keystore failure") }
func (failingKeystore) Delete(string) error       { return nil }
func (failingKeystore) Where() string             { return "nowhere" }

// When wiring fails late (the device listener's certificate authority, after
// the deck, the queue, Telegram and the map are built), or panics there, New
// stops what it built: the stop runs and nothing it started is left.
func TestNewStopsWhatItBuiltWhenWiringFails(t *testing.T) {
	for _, panics := range []bool{false, true} {
		name := "error"
		if panics {
			name = "panic"
		}
		t.Run(name, func(t *testing.T) {
			isolate(t)
			stopped := 0
			before := runtime.NumGoroutine()
			cfg := Config{Demo: true, Still: true, Version: "0.0.0-test", Host: "made-up.local", Self: "agentctl",
				LocalAddr: freeAddr(t), DeviceAddr: freeAddr(t), Keystore: failingKeystore{},
				LinkPorts: func() []boardlink.PortConfig { return nil }, OnAway: func() string { return "" },
				LANIPs: func() []string { return []string{"192.0.2.10"} }, Stopping: func() { stopped++ }}
			if panics {
				cfg.Keystore = pki.FileKeystore{Dir: filepath.Join(paths.Data(), "test-keys")}
				cfg.LANIPs = func() []string { panic("made-up wiring panic") }
			}
			var err error
			func() {
				defer func() {
					if r := recover(); (r != nil) != panics {
						t.Errorf("panic %v", r)
					}
				}()
				_, err = New(cfg)
			}()
			if !panics && (err == nil || !strings.Contains(err.Error(), "certificate authority")) {
				t.Fatalf("New: %v", err)
			}
			if stopped != 1 {
				t.Errorf("the stop ran %d times", stopped)
			}
			var now int
			for range 50 {
				if now = runtime.NumGoroutine(); now <= before {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
			buf := make([]byte, 1<<20)
			t.Errorf("%d goroutines before New, %d after it failed:\n%s", before, now, buf[:runtime.Stack(buf, true)])
		})
	}
}
