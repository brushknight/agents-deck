package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestParseState(t *testing.T) {
	out := "s a-one 1800000000\ns a two 0\nc a-one /dev/ttys001 1700000001 attached\n" +
		"c a-one /dev/ttys002 1700000009 attached,focused\np /dev/ttys101\np /dev/ttys102\nnoise\n"
	st := parseState(out, true)
	if !st.Running || len(st.Activity) != 2 || st.Activity["a-one"].Unix() != 1800000000 || !st.Activity["a two"].IsZero() {
		t.Fatalf("sessions: %+v", st.Activity)
	}
	if len(st.Clients) != 2 || st.Clients[0].TTY != "/dev/ttys002" || !st.Clients[0].Focused {
		t.Fatalf("clients, most recent first: %+v", st.Clients)
	}
	if len(st.PaneTTYs) != 2 || !st.PaneTTYs["/dev/ttys101"] {
		t.Fatalf("panes: %v", st.PaneTTYs)
	}
	if st := parseState("", false); st.Running || st.Activity == nil || st.PaneTTYs == nil {
		t.Fatalf("no server: %+v", st)
	}
}

// Look gives what the three separate lists give, in one call.
func TestLookMatchesTheLists(t *testing.T) {
	if _, err := exec.LookPath(Bin); err != nil {
		t.Skip("no tmux")
	}
	old := Socket
	Socket = fmt.Sprintf("agentsdeck-test-l%d", os.Getpid())
	t.Cleanup(func() { _, _ = run("kill-server"); Socket = old })
	if st := Look(); st.Running || st.Failed || len(st.Activity) != 0 {
		t.Fatalf("no server yet: %+v", st)
	}
	for _, name := range []string{"one", "two"} {
		if err := NewSession(name, t.TempDir(), nil, []string{"cat"}); err != nil {
			t.Fatal(err)
		}
	}
	st := Look()
	act, panes := SessionActivity(), PaneTTYs()
	if !st.Running || len(st.Activity) != 2 || !st.Activity["one"].Equal(act["one"]) || len(panes) != 2 {
		t.Fatalf("look %+v, lists %v %v", st, act, panes)
	}
	for p := range panes {
		if !st.PaneTTYs[p] {
			t.Fatalf("pane %s missing: %v", p, st.PaneTTYs)
		}
	}
	if len(st.Clients) != 0 || len(ClientList()) != 0 {
		t.Fatalf("no clients: %+v", st.Clients)
	}
}

// A tmux call that fails says nothing about the sessions: Look marks it
// failed, apart from tmux answering that no server runs.
func TestLookFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no tmux on Windows")
	}
	old, oldSock := Bin, Socket
	Bin, Socket = filepath.Join(t.TempDir(), "no-tmux-here"), "agentsdeck-test-none"
	t.Cleanup(func() { Bin, Socket = old, oldSock })
	if st := Look(); st.Running || !st.Failed {
		t.Fatalf("a call that couldn't run: %+v", st)
	}
}

func TestNoServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no tmux on Windows")
	}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&exec.ExitError{Stderr: []byte("no server running on /tmp/tmux-501/agentsdeck-test\n")}, true},
		{&exec.ExitError{Stderr: []byte("error connecting to /tmp/tmux-501/agentsdeck-test (No such file or directory)\n")}, true},
		{&exec.ExitError{Stderr: []byte("error connecting to /tmp/tmux-501/agentsdeck-test (Permission denied)\n")}, false},
		{&exec.ExitError{}, false}, // killed on the timeout: nothing said
		{exec.ErrNotFound, false},
	} {
		if got := noServer(c.err); got != c.want {
			t.Errorf("noServer(%v %q) = %v", c.err, stderrOf(c.err), got)
		}
	}
}

func stderrOf(err error) string {
	if ee, ok := err.(*exec.ExitError); ok {
		return string(ee.Stderr)
	}
	return ""
}

// A server that died without cleaning up (killed) leaves its socket behind:
// tmux then says no server runs, a real answer, not a failed call.
func TestLookAfterServerKilled(t *testing.T) {
	if _, err := exec.LookPath(Bin); err != nil || runtime.GOOS == "windows" {
		t.Skip("no tmux")
	}
	old := Socket
	Socket = fmt.Sprintf("agentsdeck-test-x%d", os.Getpid()) // our own server only
	t.Cleanup(func() { _, _ = run("kill-server"); Socket = old })
	if err := NewSession("one", t.TempDir(), nil, []string{"cat"}); err != nil {
		t.Fatal(err)
	}
	out, err := run("display-message", "-p", "#{pid} #{socket_path}")
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	var sock string
	if _, err := fmt.Sscan(out, &pid, &sock); err != nil || pid <= 1 {
		t.Fatalf("server pid: %q %v", out, err)
	}
	t.Cleanup(func() { os.Remove(sock) })
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil { // the server this test started
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ { // until it is gone
		if st := Look(); !st.Running {
			if st.Failed {
				t.Fatalf("a killed server reads as a failed call: %+v", st)
			}
			if _, err := os.Stat(sock); err != nil {
				t.Logf("socket removed (%v): checked the no-socket answer instead", err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the server is still answering")
}
