//go:build !windows

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
)

// fakeHerdrCLI puts a fake herdr on a PATH of its own (and HOME in a temp
// folder, so no real herdr or socket is found). It answers machine list
// from machines.json, `--machine <id> api snapshot` from snap-<id>.json and
// pane read from screen.txt; a fail-<id> file makes that machine's calls
// fail as an SSH error would. Every call's argv is logged.
type fakeHerdrCLI struct{ dir string }

func newFakeHerdrCLI(t *testing.T) *fakeHerdrCLI {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
dir='` + dir + `'
for a in "$@"; do printf '%s\0' "$a" >> "$dir/argv"; done
printf '\036' >> "$dir/argv"
if [ "$1" = machine ]; then cat "$dir/machines.json"; exit 0; fi
if [ "$1" = --machine ]; then
  m=$2; shift 2
  if [ -e "$dir/fail-$m" ]; then echo "ssh: connect to host 192.0.2.7 port 22: Connection refused" >&2; exit 255; fi
  case "$1 $2" in
  "api snapshot") cat "$dir/snap-$m.json" ;;
  "pane read") cat "$dir/screen.txt" ;;
  *) echo '{"id":"cli:request","result":{"type":"ok"}}' ;;
  esac
  exit 0
fi
exit 2
`
	if err := os.WriteFile(filepath.Join(dir, "herdr"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERDR_SOCKET_PATH", "")
	f := &fakeHerdrCLI{dir}
	f.write(t, "machines.json", `[{"id":"p1","label":"Build machine","target":"build","session":"default","enabled":true,"selected":false},
{"id":"p2","label":"Old box","target":"old","session":"default","enabled":false,"selected":false}]`)
	f.write(t, "screen.txt", questionScreen)
	return f
}

func (f *fakeHerdrCLI) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// snapshot writes machine id's answer to api snapshot.
func (f *fakeHerdrCLI) snapshot(t *testing.T, id string, snap herdr.Snapshot) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"id": "cli:api:snapshot", "result": map[string]any{"type": "session_snapshot", "snapshot": snap}})
	f.write(t, "snap-"+id+".json", string(b))
}

// calls is every call's argv, in order.
func (f *fakeHerdrCLI) calls() [][]string {
	b, _ := os.ReadFile(filepath.Join(f.dir, "argv"))
	var out [][]string
	for _, rec := range strings.Split(string(b), "\x1e") {
		if rec == "" {
			continue
		}
		args := strings.Split(rec, "\x00")
		out = append(out, args[:len(args)-1])
	}
	return out
}

func remoteSnap(status string, seq int64) herdr.Snapshot {
	return herdr.Snapshot{
		Workspaces: []herdr.Workspace{{ID: "w1", Label: "api"}},
		Agents: []herdr.Agent{{TerminalID: "term_1", PaneID: "w1:p1", WorkspaceID: "w1", Agent: "claude", Name: "review",
			Status: status, Cwd: "/srv/api", StateChangeSeq: seq}},
	}
}

func on() *bool { b := true; return &b }

// readMachines reads herdr's machine list and each machine once, as the
// watcher's loop does.
func readMachines(t *testing.T, d *Daemon) {
	t.Helper()
	bin := herdr.Bin()
	ms, err := herdr.Machines(context.Background(), bin)
	if err != nil {
		t.Fatal(err)
	}
	d.setHerdrMachines(ms)
	for _, id := range d.herdrMachinesDue(time.Now()) {
		d.readHerdrMachine(context.Background(), bin, id)
	}
}

// The agents on a herdr machine show with the machine's label in their
// title, apart from a local agent with the same terminal id; a prompt to
// one goes through `herdr --machine <id> pane send-text`, the text one
// argument, quotes and newlines included.
func TestHerdrMachineAgentsOnTheDeck(t *testing.T) {
	f := newFakeHerdrCLI(t)
	f.snapshot(t, "p1", remoteSnap("idle", 1))
	d := &Daemon{Store: store.New(nil, "test", "0"), Cfg: Config{HerdrMachines: on()}}
	readMachines(t, d)
	for _, c := range f.calls() {
		if len(c) > 1 && c[0] == "--machine" && c[1] != "p1" {
			t.Fatalf("a disabled machine was read: %q", c)
		}
	}

	local := map[string]herdr.Snapshot{sock: remoteSnap("idle", 1)}
	local[sock].Agents[0].Name = ""
	d.syncHerdrAll(local, d.herdrRemote(time.Now()))
	rid, lid := herdrAgentID(herdr.MachineSocket("p1"), "term_1"), herdrAgentID(sock, "term_1")
	if rid == lid {
		t.Fatal("the remote and the local agent share an id")
	}
	r, ok := d.Store.Get(rid)
	if !ok || r.A.Title != "review · Build machine" || r.A.App != "herdr" || r.HerdrSocket != "machine:p1" || r.HerdrPane != "w1:p1" {
		t.Fatalf("remote agent: %v %+v", ok, r)
	}
	if l, ok := d.Store.Get(lid); !ok || l.A.Title != "api" || l.HerdrSocket != sock {
		t.Fatalf("local agent: %v %+v", ok, l)
	}

	text := `fix "the" tests; don't $(rm -rf x) ` + "`echo hi`"
	if err := d.Prompt(rid, text, false); err != nil {
		t.Fatal(err)
	}
	var sent, keys []string
	for _, c := range f.calls() {
		if len(c) >= 5 && c[0] == "--machine" && c[2] == "pane" && c[3] == "send-text" {
			sent = c
		}
		if len(c) >= 5 && c[0] == "--machine" && c[2] == "pane" && c[3] == "send-keys" {
			keys = c
		}
	}
	if len(sent) != 6 || sent[1] != "p1" || sent[4] != "w1:p1" || sent[5] != text {
		t.Fatalf("send-text argv: %q", sent)
	}
	if len(keys) != 6 || keys[1] != "p1" || keys[4] != "w1:p1" || keys[5] != "enter" {
		t.Fatalf("send-keys argv: %q", keys)
	}
	if err := d.Prompt(rid, "line one\nline \"two\"", false); err != nil {
		t.Fatal(err)
	}
	cs := f.calls()
	for i := len(cs) - 1; i >= 0; i-- {
		if c := cs[i]; len(c) >= 4 && c[3] == "send-text" {
			if len(c) != 6 || !strings.Contains(c[5], "line one\nline \"two\"") {
				t.Fatalf("multi-line send-text argv: %q", c)
			}
			break
		}
	}
}

// A question on a herdr machine: its options come from the screen read
// with that machine's snapshot, once per question.
func TestHerdrMachineQuestion(t *testing.T) {
	f := newFakeHerdrCLI(t)
	f.snapshot(t, "p1", remoteSnap("blocked", 2))
	d := &Daemon{Store: store.New(nil, "test", "0"), Cfg: Config{HerdrMachines: on()}}
	readMachines(t, d)
	d.syncHerdrAll(nil, d.herdrRemote(time.Now()))
	e, _ := d.Store.Get(herdrAgentID(herdr.MachineSocket("p1"), "term_1"))
	if p := e.A.Waiting; e.A.Status != model.Waiting || p == nil || len(p.Options) != 4 {
		t.Fatalf("blocked remote agent: %+v / %+v", e.A, p)
	}
	reads := func() int {
		n := 0
		for _, c := range f.calls() {
			if len(c) >= 4 && c[2] == "pane" && c[3] == "read" {
				n++
			}
		}
		return n
	}
	d.herdr.machines["p1"].next = time.Time{}
	readMachines(t, d)
	if n := reads(); n != 1 {
		t.Fatalf("the same question's screen was read %d times", n)
	}
}

// A machine that stops answering is tried again only after the backoff,
// keeps its agents for the window after its last good read, then they go.
// Each new error is logged once, and its recovery once.
func TestHerdrMachineThatFails(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := newFakeHerdrCLI(t)
	f.snapshot(t, "p1", remoteSnap("idle", 1))
	d := &Daemon{Store: store.New(nil, "test", "0"), Cfg: Config{HerdrMachines: on()}}
	readMachines(t, d)
	d.syncHerdrAll(nil, d.herdrRemote(time.Now()))
	id := herdrAgentID(herdr.MachineSocket("p1"), "term_1")
	if _, ok := d.Store.Get(id); !ok {
		t.Fatal("remote agent missing")
	}

	f.write(t, "fail-p1", "")
	d.herdr.machines["p1"].next = time.Time{}
	readMachines(t, d)
	readMachines(t, d) // backing off: not read again
	x := d.herdr.machines["p1"]
	if x.err == "" || !strings.Contains(x.err, "Connection refused") || !x.next.After(time.Now().Add(herdrMachineBackoff-time.Second)) {
		t.Fatalf("after a failure: err %q, next %v", x.err, x.next)
	}
	if n := strings.Count(logs.String(), "Connection refused"); n != 1 {
		t.Fatalf("the error was logged %d times:\n%s", n, logs.String())
	}
	if hm := d.HerdrMachines(); len(hm) != 1 || hm[0].Reachable || hm[0].Label != "Build machine" || hm[0].Error == "" {
		t.Fatalf("doctor's view: %+v", hm)
	}

	// Within the window the agent stays; after it, it goes.
	d.syncHerdrAll(nil, d.herdrRemote(time.Now()))
	if _, ok := d.Store.Get(id); !ok {
		t.Fatal("the agent went at the first failure")
	}
	d.syncHerdrAll(nil, d.herdrRemote(time.Now().Add(herdrMachineWindow+time.Second)))
	if _, ok := d.Store.Get(id); ok {
		t.Fatal("the agent stayed after the window")
	}

	// Back: read again once the backoff is over, logged once.
	os.Remove(filepath.Join(f.dir, "fail-p1"))
	x.next = time.Time{}
	readMachines(t, d)
	if !strings.Contains(logs.String(), "herdr machine Build machine: reachable again") {
		t.Fatalf("recovery not logged:\n%s", logs.String())
	}
	if hm := d.HerdrMachines(); len(hm) != 1 || !hm[0].Reachable {
		t.Fatalf("doctor's view after recovery: %+v", hm)
	}
}

// The herdr CLI runs only with "herdrMachines": true, and never on a test
// deck. The enabled case shows the fake would have been called.
func TestHerdrMachinesOnlyWhenTurnedOn(t *testing.T) {
	herdrMachineEvery = 20 * time.Millisecond
	t.Cleanup(func() { herdrMachineEvery = 5 * time.Second })
	for _, c := range []struct {
		name     string
		cfg      Config
		isolated bool
		ran      bool
	}{
		{"unset", Config{}, false, false},
		{"false", Config{HerdrMachines: new(bool)}, false, false},
		{"herdr off", Config{HerdrMachines: on(), Herdr: new(bool)}, false, false},
		{"test deck", Config{HerdrMachines: on()}, true, false},
		{"on", Config{HerdrMachines: on()}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHerdrCLI(t)
			f.snapshot(t, "p1", remoteSnap("idle", 1))
			d := &Daemon{Store: store.New(nil, "test", "0"), Cfg: c.cfg, Isolated: c.isolated}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() { d.WatchHerdr(ctx); close(done) }()
			// Long enough for a first call; the stop kills a call under way,
			// so the enabled case stops once one is logged.
			for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end) || c.ran && time.Now().Before(end.Add(5*time.Second)); {
				if len(f.calls()) > 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
			<-done
			if ran := len(f.calls()) > 0; ran != c.ran {
				t.Fatalf("herdr ran: %v, want %v (%q)", ran, c.ran, f.calls())
			}
		})
	}
}
