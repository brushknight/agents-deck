package terminaltest

import (
	"bufio"
	"embed"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The apps that run agents themselves are never asked in a test: their
// answers are recorded in testdata/<app>.json, in the shape each app's
// client reads. A fake app answers from the recording and refuses anything
// not in it. herdr and cmux are served on a socket of the test's own (Serve);
// Orca's CLI is the test binary playing it (OrcaCLI).

//go:embed testdata/*.json
var recordings embed.FS

// Recording is one app's answers.
type Recording struct {
	Handle    string          `json:"handle"`
	Screen    string          `json:"screen"` // what capture gives back, exactly
	Exchanges []Exchange      `json:"exchanges"`
	Gone      json.RawMessage `json:"gone"`  // the answer to anything once the agent is gone
	Hooks     json.RawMessage `json:"hooks"` // cmux: its Claude hooks' state file, as a JSON string
}

// Exchange is one request for an ask, and the app's answer.
type Exchange struct {
	Ask     string          `json:"ask"`
	Request json.RawMessage `json:"request"` // Orca: the CLI's arguments; herdr, cmux: method and params
	Answer  json.RawMessage `json:"answer"`  // a JSON string is sent as plain text
}

// Load reads app's recording.
func Load(t testing.TB, app string) Recording {
	t.Helper()
	b, err := recordings.ReadFile("testdata/" + app + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var r Recording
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

// Line is an answer as the app writes it: one line.
func (x Exchange) Line() []byte { return answerLine(x.Answer) }

func answerLine(raw json.RawMessage) []byte {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []byte(text)
	}
	return []byte(canon(raw))
}

// HooksFile is cmux's hooks file with pid as each session's process.
func (r Recording) HooksFile(pid int) string {
	var f string
	_ = json.Unmarshal(r.Hooks, &f)
	b, _ := json.Marshal(pid)
	return strings.ReplaceAll(f, `"pid": 0`, `"pid": `+string(b))
}

// answer finds the recorded answer to a request.
func (r Recording) answer(req string, gone bool) ([]byte, bool) {
	if gone {
		return answerLine(r.Gone), true
	}
	for _, x := range r.Exchanges {
		if canon(x.Request) == req {
			return x.Line(), true
		}
	}
	return nil, false
}

// Want is what the deck must send for each ask, one request a line.
func (r Recording) Want() map[string]string {
	w := map[string]string{}
	for _, x := range r.Exchanges {
		w[x.Ask] += canon(x.Request) + "\n"
	}
	return w
}

// Fake is an app answering from its recording over a socket.
type Fake struct {
	rec  Recording
	mu   sync.Mutex
	got  []string
	gone bool
}

// Sent is what arrived since the last call, one request a line.
func (f *Fake) Sent(*testing.T, string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := ""
	for _, r := range f.got {
		s += r + "\n"
	}
	f.got = nil
	return s
}

// Gone makes the app answer everything as if the agent had gone.
func (f *Fake) Gone(*testing.T) {
	f.mu.Lock()
	f.gone = true
	f.mu.Unlock()
}

// Serve answers a herdr or cmux socket from the recording: one request a
// connection, one line each way, as both apps do. unexpected is the
// answer to a request the recording doesn't have. It returns the fake and
// its socket's path, in a folder of the test's own.
func Serve(t testing.TB, r Recording, unexpected string) (*Fake, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "term") // short: socket paths have a length limit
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
	f := &Fake{rec: r}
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
			m, _ := json.Marshal(req.Method)
			key := canon([]byte(`{"method":` + string(m) + `,"params":` + string(req.Params) + `}`))
			f.mu.Lock()
			f.got = append(f.got, key)
			gone := f.gone
			f.mu.Unlock()
			ans, ok := r.answer(key, gone)
			if !ok {
				ans = []byte(unexpected)
			}
			_, _ = c.Write(append(ans, '\n'))
			c.Close()
		}
	}()
	return f, path
}

// orcaEnv names the folder of a test that runs its own binary as Orca's CLI.
const orcaEnv = "AGENTSDECK_FAKE_ORCA"

// OrcaCLI is Orca's CLI played by the test binary: its recording and the
// calls it got are in Dir. The test package's TestMain hands each call to
// RunOrcaCLI.
type OrcaCLI struct{ Dir string }

// StartOrcaCLI makes the test binary play Orca's CLI from the recording, and
// returns the path to run it by. ORCA_USER_DATA_PATH points at an empty
// folder, so an Orca client never finds a running Orca's socket.
func StartOrcaCLI(t testing.TB) (OrcaCLI, string) {
	t.Helper()
	dir := t.TempDir()
	b, err := recordings.ReadFile("testdata/orca.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orca.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(orcaEnv, dir)
	t.Setenv("ORCA_USER_DATA_PATH", t.TempDir())
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return OrcaCLI{dir}, self
}

// Sent is what the CLI was asked since the last call, one call a line.
func (o OrcaCLI) Sent(*testing.T, string) string {
	calls := filepath.Join(o.Dir, "calls")
	b, _ := os.ReadFile(calls)
	_ = os.Remove(calls)
	return string(b)
}

// Gone makes the CLI answer everything as if the agent had gone.
func (o OrcaCLI) Gone(t *testing.T) {
	if err := os.WriteFile(filepath.Join(o.Dir, "gone"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// RunOrcaCLI is for TestMain: when this run of the test binary is a call to
// the fake Orca CLI, it answers it and returns the exit code, and true.
func RunOrcaCLI(args []string) (int, bool) {
	dir := os.Getenv(orcaEnv)
	if dir == "" {
		return 0, false
	}
	b, err := os.ReadFile(filepath.Join(dir, "orca.json"))
	if err != nil {
		return 2, true
	}
	var r Recording
	if json.Unmarshal(b, &r) != nil {
		return 2, true
	}
	req, _ := json.Marshal(args)
	key := canon(req)
	if f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.WriteString(key + "\n")
		f.Close()
	}
	_, statErr := os.Stat(filepath.Join(dir, "gone"))
	ans, ok := r.answer(key, statErr == nil)
	if !ok {
		os.Stdout.WriteString(`{"ok":false,"error":{"code":"unexpected","message":"not in the recording"}}` + "\n")
		return 1, true
	}
	os.Stdout.Write(append(ans, '\n'))
	if strings.Contains(string(ans), `"ok":false`) {
		return 1, true
	}
	return 0, true
}
