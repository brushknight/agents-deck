//go:build !windows

package daemon

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/cmux"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/orca"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// The terminal contract (terminal_contract_test.go) for the apps that run
// agents themselves. None of them is asked: Orca's CLI is this test binary
// playing it (TestMain), and herdr's and cmux's sockets are served by the
// test. Both answer from testdata/terminal/<app>.json, the answers each app
// gives in the shape its client reads, and refuse anything not recorded
// there. Orca's runtime file, herdr's sockets and cmux's state files all
// point into the test's own folders.

// recording is one app's answers: testdata/terminal/<app>.json.
type recording struct {
	Handle    string          `json:"handle"`
	Screen    string          `json:"screen"` // what capture gives back, exactly
	Exchanges []exchange      `json:"exchanges"`
	Gone      json.RawMessage `json:"gone"`  // the answer to anything once the agent is gone
	Hooks     json.RawMessage `json:"hooks"` // cmux: its Claude hooks' state file
}

// exchange is one request the deck makes for an ask, and the app's answer.
type exchange struct {
	Ask     string          `json:"ask"`
	Request json.RawMessage `json:"request"` // Orca: the CLI's arguments; herdr, cmux: method and params
	Answer  json.RawMessage `json:"answer"`  // a JSON string is sent as plain text
}

func loadRecording(t *testing.T, app string) recording {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "terminal", app+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var r recording
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("%s.json: %v", app, err)
	}
	return r
}

// canon is a request in one spelling: keys sorted, no spaces.
func canon(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "unreadable " + string(raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// line is an answer as the app writes it: one line.
func (x exchange) line() []byte { return answerLine(x.Answer) }

func answerLine(raw json.RawMessage) []byte {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []byte(text)
	}
	return []byte(canon(raw))
}

// answer finds the recorded answer to a request.
func (r recording) answer(req string, gone bool) ([]byte, bool) {
	if gone {
		return answerLine(r.Gone), true
	}
	for _, x := range r.Exchanges {
		if canon(x.Request) == req {
			return x.line(), true
		}
	}
	return nil, false
}

// want is what the deck must send for each ask, one request a line.
func (r recording) want() map[string]string {
	w := map[string]string{}
	for _, x := range r.Exchanges {
		w[x.Ask] += canon(x.Request) + "\n"
	}
	return w
}

// appLog keeps the requests an app got, in order.
type appLog struct {
	mu   sync.Mutex
	got  []string
	gone bool
}

func (l *appLog) add(req string) {
	l.mu.Lock()
	l.got = append(l.got, req)
	l.mu.Unlock()
}

// sent is what arrived since the last call, one request a line.
func (l *appLog) sent(*testing.T, string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := ""
	for _, r := range l.got {
		s += r + "\n"
	}
	l.got = nil
	return s
}

// serveRecording answers a herdr or cmux socket from the recording: one
// request a connection, one line each way, as both apps do.
func serveRecording(t *testing.T, r recording, log *appLog, unexpected []byte) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "i00") // short: socket paths have a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "app.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			var req struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			_ = json.Unmarshal(line, &req)
			key := canon([]byte(`{"method":` + mustJSON(req.Method) + `,"params":` + string(req.Params) + `}`))
			log.add(key)
			log.mu.Lock()
			gone := log.gone
			log.mu.Unlock()
			ans, ok := r.answer(key, gone)
			if !ok {
				ans = unexpected
			}
			_, _ = c.Write(append(ans, '\n'))
			c.Close()
		}
	}()
	return path
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestTerminalContractHerdr(t *testing.T) {
	r := loadRecording(t, "herdr")
	log := &appLog{}
	sock := serveRecording(t, r, log, []byte(`{"id":"agentsdeck","error":{"code":"unexpected","message":"not in the recording"}}`))
	t.Setenv("HERDR_SOCKET_PATH", sock)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	fastPrompts(t)

	d := &Daemon{Store: store.New("", "test", "0")}
	id := herdrAgentID(sock, "term_1")
	add := func() {
		d.Store.Add(&store.Entry{External: true, HerdrSocket: sock, HerdrPane: r.Handle,
			A: model.Agent{ID: id, Tool: "claude", External: true, App: "herdr", Status: model.Running}})
	}
	add()
	h, _ := d.harnessOf(mustGet(t, d, id))
	c := d.herdrClient(sock)
	runTerminalContract(t, contractTerm{
		handle:    r.Handle,
		typ:       func(text string) error { return h.prompt(mustGet(t, d, id), text) },
		keys:      func(key string) error { return h.send(mustGet(t, d, id), key) },
		interrupt: func() error { return d.interrupt(id) },
		// Daemon.herdrFocus then raises the terminal herdr runs in, on the
		// Mac: the contract stops at herdr.
		focus:   func() error { return c.Focus(r.Handle) },
		kill:    func() error { return d.Dismiss(id) },
		capture: func() (string, error) { return c.Screen(r.Handle) },
		list: func() ([]string, error) {
			snap, err := c.Read()
			var panes []string
			for _, a := range snap.Agents {
				panes = append(panes, a.PaneID)
			}
			return panes, err
		},
		sent:   log.sent,
		want:   r.want(),
		screen: r.Screen,
		gone: func(*testing.T) {
			add()
			log.mu.Lock()
			log.gone = true
			log.mu.Unlock()
		},
	})
}

func TestTerminalContractCmux(t *testing.T) {
	r := loadRecording(t, "cmux")
	// Once cmux lets the deck in, Client.Focus brings the cmux app forward
	// on the Mac: the recording must keep cmux refusing.
	for _, x := range r.Exchanges {
		if x.Ask == "focus" && !strings.Contains(strings.ToLower(string(x.line())), "access denied") {
			t.Fatalf("cmux.json: the focus answer must be cmux's refusal, or the test opens cmux: %s", x.line())
		}
	}
	log := &appLog{}
	sock := serveRecording(t, r, log, []byte(`{"ok":false,"id":"agentsdeck","error":{"code":"unexpected","message":"not in the recording"}}`))
	t.Setenv("CMUX_SOCKET_PATH", sock)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home) // cmux's Claude hooks' file is read from here
	hooks := filepath.Join(cmux.StateDir(), "claude-hook-sessions.json")
	if err := os.MkdirAll(filepath.Dir(hooks), 0o700); err != nil {
		t.Fatal(err)
	}
	// A session counts while its process lives: the test's own stands in.
	var hookFile string
	if err := json.Unmarshal(r.Hooks, &hookFile); err != nil {
		t.Fatal(err)
	}
	hookFile = strings.ReplaceAll(hookFile, `"pid": 0`, `"pid": `+mustJSON(os.Getpid()))
	if err := os.WriteFile(hooks, []byte(hookFile), 0o600); err != nil {
		t.Fatal(err)
	}
	fastPrompts(t)

	d := &Daemon{Store: store.New("", "test", "0")}
	d.cmux.dial = func() cmuxAPI { return cmux.Client{Socket: sock} }
	id := cmuxAgentID(r.Handle)
	add := func() {
		d.Store.Add(&store.Entry{External: true, CmuxSurface: r.Handle,
			A: model.Agent{ID: id, Tool: "claude", External: true, App: "cmux", Status: model.Running}})
	}
	add()
	h, _ := d.harnessOf(mustGet(t, d, id))
	c := d.cmuxClient()
	runTerminalContract(t, contractTerm{
		handle:    r.Handle,
		typ:       func(text string) error { return h.prompt(mustGet(t, d, id), text) },
		keys:      func(key string) error { return h.send(mustGet(t, d, id), key) },
		interrupt: func() error { return d.interrupt(id) },
		// The recording is cmux outside Automation mode, which refuses: once
		// it lets the deck in, Client.Focus also brings the cmux app forward
		// on the Mac, which a test must not do.
		focus:    func() error { return c.Focus(r.Handle) },
		focusErr: func(err error) bool { return errors.Is(err, cmux.ErrDenied) },
		kill:     func() error { return d.Dismiss(id) },
		capture:  func() (string, error) { return c.Screen(r.Handle) },
		list: func() ([]string, error) {
			list, err := cmux.Sessions()
			var surfaces []string
			for _, s := range list {
				surfaces = append(surfaces, s.Surface)
			}
			return surfaces, err
		},
		sent:   log.sent,
		want:   r.want(),
		screen: r.Screen,
		gone: func(t *testing.T) {
			add()
			log.mu.Lock()
			log.gone = true
			log.mu.Unlock()
			if err := os.Remove(hooks); err != nil { // cmux drops a session when it ends
				t.Fatal(err)
			}
		},
	})
}

// fakeOrcaEnv names the folder of a test that runs this binary as Orca's CLI.
const fakeOrcaEnv = "AGENTSDECK_I00_FAKE_ORCA"

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeOrcaEnv); dir != "" {
		os.Exit(fakeOrcaCLI(dir, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeOrcaCLI answers one `orca … --json` call from the recording in dir,
// and logs it.
func fakeOrcaCLI(dir string, args []string) int {
	b, err := os.ReadFile(filepath.Join(dir, "orca.json"))
	if err != nil {
		return 2
	}
	var r recording
	if json.Unmarshal(b, &r) != nil {
		return 2
	}
	req := canon([]byte(mustJSON(args)))
	if f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString(req + "\n")
		f.Close()
	}
	_, statErr := os.Stat(filepath.Join(dir, "gone"))
	ans, ok := r.answer(req, statErr == nil)
	if !ok {
		os.Stdout.WriteString(`{"ok":false,"error":{"code":"unexpected","message":"not in the recording"}}` + "\n")
		return 1
	}
	os.Stdout.Write(append(ans, '\n'))
	if strings.Contains(string(ans), `"ok":false`) {
		return 1
	}
	return 0
}

func TestTerminalContractOrca(t *testing.T) {
	r := loadRecording(t, "orca")
	dir := t.TempDir()
	b, _ := os.ReadFile(filepath.Join("testdata", "terminal", "orca.json"))
	if err := os.WriteFile(filepath.Join(dir, "orca.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeOrcaEnv, dir)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	// No runtime file here: the client takes the CLI, never a running Orca's socket.
	t.Setenv("ORCA_USER_DATA_PATH", t.TempDir())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fastPrompts(t)

	d := &Daemon{Store: store.New("", "test", "0")}
	c := orca.Client{Bin: self}
	d.orca.client = c
	const pane = "tab-1:leaf-1"
	id := orcaAgentID(pane)
	add := func() {
		d.Store.Add(&store.Entry{External: true, OrcaTerminal: r.Handle, OrcaPane: pane,
			A: model.Agent{ID: id, Tool: "claude", External: true, App: "orca", Status: model.Running}})
	}
	add()
	h, _ := d.harnessOf(mustGet(t, d, id))
	calls := filepath.Join(dir, "calls")
	runTerminalContract(t, contractTerm{
		handle:    r.Handle,
		typ:       func(text string) error { return h.prompt(mustGet(t, d, id), text) },
		keys:      func(key string) error { return h.send(mustGet(t, d, id), key) },
		interrupt: func() error { return d.interrupt(id) },
		// Daemon.orcaFocus then brings the Orca app forward on the Mac: the
		// contract stops at Orca's CLI.
		focus:   func() error { return c.Switch(r.Handle) },
		kill:    func() error { return d.Dismiss(id) },
		capture: func() (string, error) { return c.Screen(r.Handle) },
		list: func() ([]string, error) {
			snap, err := c.Read()
			var handles []string
			for _, tm := range snap.Terminals {
				handles = append(handles, tm.Handle)
			}
			return handles, err
		},
		sent: func(*testing.T, string) string {
			b, _ := os.ReadFile(calls)
			_ = os.Remove(calls)
			return string(b)
		},
		want:   r.want(),
		screen: r.Screen,
		gone: func(t *testing.T) {
			add()
			if err := os.WriteFile(filepath.Join(dir, "gone"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	})
}

func mustGet(t *testing.T, d *Daemon, id string) store.Entry {
	t.Helper()
	e, ok := d.Store.Get(id)
	if !ok {
		t.Fatalf("agent %s not on the deck", id)
	}
	return e
}
