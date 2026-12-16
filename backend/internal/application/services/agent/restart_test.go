package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// restartTmux stands in for tmux and the agents' Claude processes. resume says
// what the "Claude" started by NewSession does: "ok" comes up on the session
// it was given (and writes a line to its transcript), "quit" exits at once,
// "other" comes up on another session.
type restartTmux struct {
	mu      sync.Mutex
	alive   map[string]bool // tmux session name: running
	sent    []string        // keys typed
	started [][]string      // NewSession argv
	resume  map[string]string
	d       *Daemon
}

func newRestartTmux(t *testing.T, d *Daemon) *restartTmux {
	f := &restartTmux{alive: map[string]bool{}, resume: map[string]string{}, d: d}
	old := []any{restartDelay, restartQuit, restartGap, restartVerify}
	restartDelay, restartQuit, restartGap, restartVerify = 5*time.Millisecond, 300*time.Millisecond, 5*time.Millisecond, 500*time.Millisecond
	oPID, oSend, oKill, oHas, oNew, oAlive := rsPanePID, rsSend, rsKill, rsHas, rsNew, rsAlive
	t.Cleanup(func() {
		restartDelay, restartQuit, restartGap, restartVerify = old[0].(time.Duration), old[1].(time.Duration), old[2].(time.Duration), old[3].(time.Duration)
		rsPanePID, rsSend, rsKill, rsHas, rsNew, rsAlive = oPID, oSend, oKill, oHas, oNew, oAlive
	})
	rsPanePID = func(name string) int {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.alive[name] {
			return 4242
		}
		return 0
	}
	rsAlive = func(int) bool { return false } // the pane's process: gone once the session is
	rsHas = func(name string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.alive[name] }
	rsKill = func(name string) error { f.mu.Lock(); f.alive[name] = false; f.mu.Unlock(); return nil }
	rsSend = func(name, literal string, keys ...string) error {
		f.mu.Lock()
		f.sent = append(f.sent, name+":"+literal)
		if literal == "/exit" {
			f.alive[name] = false
		}
		f.mu.Unlock()
		return nil
	}
	rsNew = func(name, dir string, env, argv []string) error {
		f.mu.Lock()
		f.started = append(f.started, argv)
		id := strings.TrimPrefix(name, "a-")
		how := f.resume[id]
		f.alive[name] = how != "quit"
		f.mu.Unlock()
		go func() {
			time.Sleep(20 * time.Millisecond)
			switch how {
			case "quit":
			case "other": // Claude reports another session (its hooks)
				f.d.Store.Update(id, func(e *sessions.Entry) bool {
					e.SessionID = "99999999-0000-4000-8000-000000000000"
					e.SetStatus(model.Idle)
					return true
				})
			default: // back on its own session: it goes on with the transcript
				e, _ := f.d.Store.Get(id)
				fh, _ := os.OpenFile(e.Transcript, os.O_APPEND|os.O_WRONLY, 0o600)
				fh.WriteString(`{"type":"system","note":"resumed"}` + "\n")
				fh.Close()
				f.d.Store.Update(id, func(e *sessions.Entry) bool { e.SetStatus(model.Idle); return true })
			}
		}()
		return nil
	}
	return f
}

func (f *restartTmux) snapshot() (sent []string, started [][]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...), append([][]string(nil), f.started...)
}

// addAgent puts an idle Claude agent with a conversation on the deck.
func addRestartAgent(t *testing.T, d *Daemon, f *restartTmux, id, session string) string {
	t.Helper()
	dir := t.TempDir()
	tr := filepath.Join(dir, session+".jsonl")
	if session != "" {
		if err := os.WriteFile(tr, []byte(`{"type":"user","text":"made-up: first ask"}`+"\n"+`{"type":"assistant","text":"made-up: the last reply before the restart"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-" + id), SessionID: session, Transcript: tr,
		A: model.Agent{ID: id, Title: "made-up " + id, Tool: "claude", Status: model.Idle, Cwd: dir, Folder: "work"}})
	f.mu.Lock()
	f.alive["a-"+id] = true
	f.mu.Unlock()
	return tr
}

func waitRestartDone(t *testing.T, d *Daemon, id string) model.RestartResult {
	t.Helper()
	for range 200 {
		if r := d.RestartStatus(id); r.Result != "" && r.Result != model.RestartStarted {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s: the restart never finished", id)
	return model.RestartResult{}
}

const sessA = "11111111-2222-4333-8444-555555555555"

// (a) and (b): the same session id, --resume <it>, and the same transcript,
// continued: the last messages before the restart are still there.
func TestRestartResumesTheSameConversation(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	tr := addRestartAgent(t, d, f, "k3f9a2", sessA)
	if r := d.Restart("k3f9a2", false, false); r.Result != model.RestartStarted {
		t.Fatalf("restart: %+v", r)
	}
	if r := waitRestartDone(t, d, "k3f9a2"); r.Result != model.RestartDone {
		t.Fatalf("result %+v", r)
	}
	sent, started := f.snapshot()
	if len(sent) != 1 || sent[0] != "a-k3f9a2:/exit" {
		t.Errorf("keys %q (want a clean /exit)", sent)
	}
	if len(started) != 1 || !strings.Contains(strings.Join(started[0], " "), "'--resume' '"+sessA+"'") {
		t.Fatalf("started %q", started)
	}
	e, _ := d.Store.Get("k3f9a2")
	if e.SessionID != sessA || e.Transcript != tr || e.TmuxName != "a-k3f9a2" || e.A.Title != "made-up k3f9a2" {
		t.Fatalf("after: session %q transcript %q tmux %q title %q", e.SessionID, e.Transcript, e.TmuxName, e.A.Title)
	}
	b, _ := os.ReadFile(tr)
	if !strings.Contains(string(b), "the last reply before the restart") || !strings.HasSuffix(string(b), `{"type":"system","note":"resumed"}`+"\n") {
		t.Fatalf("transcript not continued:\n%s", b)
	}
}

// (c): no session to resume: refused before anything is typed or started.
func TestRestartRefusesWithoutASession(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "nosess", "")
	tr := addRestartAgent(t, d, f, "gonetr", sessA)
	os.Remove(tr) // the transcript is gone
	for _, id := range []string{"nosess", "gonetr"} {
		r := d.Restart(id, true, false)
		if r.Result != model.RestartFailed || !strings.HasPrefix(r.Reason, "no session to resume") {
			t.Errorf("%s: %+v", id, r)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if sent, started := f.snapshot(); len(sent) != 0 || len(started) != 0 {
		t.Fatalf("touched an agent with no session: keys %q, started %q", sent, started)
	}
}

// (d): a failed resume starts nothing new: the agent stays ended on its own
// session, resumable, and the restart says failed.
func TestRestartFailedResumeStartsNothingNew(t *testing.T) {
	for _, how := range []string{"quit", "other"} {
		t.Run(how, func(t *testing.T) {
			d := &Daemon{Store: store.New(nil, "test", "0")}
			f := newRestartTmux(t, d)
			addRestartAgent(t, d, f, "bad001", sessA)
			f.resume["bad001"] = how
			d.Restart("bad001", false, false)
			r := waitRestartDone(t, d, "bad001")
			if r.Result != model.RestartFailed || !strings.HasPrefix(r.Reason, "resume failed") {
				t.Fatalf("result %+v", r)
			}
			_, started := f.snapshot()
			if len(started) != 1 {
				t.Fatalf("started %d times: a failed resume must not try a fresh session", len(started))
			}
			e, _ := d.Store.Get("bad001")
			if e.SessionID != sessA || e.A.Status != model.Exited || !e.A.Resumable || f.alive["a-bad001"] {
				t.Fatalf("after: session %q status %s resumable %v running %v", e.SessionID, e.A.Status, e.A.Resumable, f.alive["a-bad001"])
			}
		})
	}
}

// (e): --all-idle with one agent whose resume fails: the others are still
// restarted, the bad one fails, and nothing fresh starts. Busy ones skip.
func TestRestartIdleKeepsGoing(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "good01", "21111111-2222-4333-8444-555555555555")
	addRestartAgent(t, d, f, "bad002", "31111111-2222-4333-8444-555555555555")
	addRestartAgent(t, d, f, "good02", "41111111-2222-4333-8444-555555555555")
	addRestartAgent(t, d, f, "busy01", "51111111-2222-4333-8444-555555555555")
	d.Store.Update("busy01", func(e *sessions.Entry) bool { e.SetStatus(model.Running); return true })
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-shell1"), A: model.Agent{ID: "shell1", Tool: "shell", Status: model.Idle}})
	f.resume["bad002"] = "quit"
	res := d.RestartIdle(false)
	got := map[string]model.RestartResult{}
	for _, r := range res {
		got[r.ID] = r
	}
	for id, want := range map[string]string{"good01": model.RestartStarted, "bad002": model.RestartStarted, "good02": model.RestartStarted,
		"busy01": model.RestartSkipped, "shell1": model.RestartSkipped} {
		if got[id].Result != want {
			t.Errorf("%s: %+v, want %s", id, got[id], want)
		}
	}
	for id, want := range map[string]string{"good01": model.RestartDone, "bad002": model.RestartFailed, "good02": model.RestartDone} {
		if r := waitRestartDone(t, d, id); r.Result != want {
			t.Errorf("%s: %+v, want %s", id, r, want)
		}
	}
	_, started := f.snapshot()
	if len(started) != 3 {
		t.Fatalf("started %d sessions, want 3 (one each, no fresh retry)", len(started))
	}
	for _, argv := range started {
		if !strings.Contains(strings.Join(argv, " "), "'--resume' '") {
			t.Fatalf("started without --resume: %q", argv)
		}
	}
	if e, _ := d.Store.Get("bad002"); e.SessionID != "31111111-2222-4333-8444-555555555555" || e.A.Status != model.Exited {
		t.Fatalf("bad002 after: %q %s", e.SessionID, e.A.Status)
	}
}

// Busy agents are skipped unless forced; a dry run touches nothing.
func TestRestartRulesAndDryRun(t *testing.T) {
	d := &Daemon{Store: store.New(nil, "test", "0")}
	f := newRestartTmux(t, d)
	addRestartAgent(t, d, f, "busy02", sessA)
	d.Store.Update("busy02", func(e *sessions.Entry) bool { e.SetStatus(model.Waiting); return true })
	if r := d.Restart("busy02", false, false); r.Result != model.RestartSkipped || !strings.Contains(r.Reason, "waiting on a question") {
		t.Fatalf("busy: %+v", r)
	}
	if r := d.Restart("busy02", true, true); r.Result != model.RestartWould {
		t.Fatalf("dry, forced: %+v", r)
	}
	if r := d.Restart("nosuch", false, false); r.Result != model.RestartFailed || r.Reason != "no such agent" {
		t.Fatalf("unknown: %+v", r)
	}
	d.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-ext001"), SessionID: sessA, External: true, A: model.Agent{ID: "ext001", Tool: "claude", Status: model.Idle}})
	if r := d.Restart("ext001", true, false); r.Result != model.RestartSkipped || !strings.Contains(r.Reason, "not started by the deck") {
		t.Fatalf("watched: %+v", r)
	}
	// Ended or lost: that's agentctl resume's job, never a restart's.
	addRestartAgent(t, d, f, "ended1", sessA)
	d.Store.Update("ended1", func(e *sessions.Entry) bool { e.SetStatus(model.Exited); return true })
	addRestartAgent(t, d, f, "lost01", sessA)
	d.Store.Update("lost01", func(e *sessions.Entry) bool { e.A.Lost = true; return true })
	for _, id := range []string{"ended1", "lost01"} {
		if r := d.Restart(id, true, false); r.Result != model.RestartSkipped || !strings.HasPrefix(r.Reason, "ended") {
			t.Fatalf("%s: %+v", id, r)
		}
	}
	for _, r := range d.RestartIdle(true) {
		if (r.ID == "ended1" || r.ID == "lost01") && r.Result != model.RestartSkipped {
			t.Fatalf("restart-idle took an ended agent: %+v", r)
		}
	}
	time.Sleep(30 * time.Millisecond)
	if sent, started := f.snapshot(); len(sent)+len(started) != 0 {
		t.Fatalf("touched agents: %q %q", sent, started)
	}
}

// The source: every session a restart starts is started with --resume. There
// is no other way in the code to start one.
func TestRestartOnlyEverResumes(t *testing.T) {
	src, err := os.ReadFile("restart.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := regexp.MustCompile(`rsNew\((.*)\)`).FindAllStringSubmatch(string(src), -1)
	if len(calls) == 0 {
		t.Fatal("no rsNew call found")
	}
	for _, c := range calls {
		if !strings.Contains(c[1], `"--resume", session`) {
			t.Fatalf("a restart starts a session without --resume <its session>: %s", c[0])
		}
	}
}
