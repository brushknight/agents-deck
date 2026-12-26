//go:build !windows

package daemon

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// argvServer is stubServer that also keeps the command each session runs.
type argvServer struct {
	stubServer
	mu   sync.Mutex
	argv map[string][]string
}

func (s *argvServer) Start(name, dir string, env, argv []string) error {
	s.mu.Lock()
	s.argv[name] = argv
	s.mu.Unlock()
	return s.stubServer.Start(name, dir, env, argv)
}

// An agent started in an account runs Claude with that account's folder
// (the daemon's commands.AccountOf finds it by name); without one it runs
// in the default account, here Claude's usual folder, with no
// CLAUDE_CONFIG_DIR.
func TestCreateStartsClaudeInItsAccount(t *testing.T) {
	d, _ := wiredDaemon(t, "")
	user := t.TempDir()
	t.Setenv("HOME", user)
	if err := os.MkdirAll(filepath.Dir(paths.Config()), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := `{"accounts": [{"name": "personal", "dir": "~/.claude", "color": "yellow"}, {"name": "work", "dir": "~/.claude-work", "color": "teal"}], "account": "personal"}`
	if err := os.WriteFile(paths.Config(), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &argvServer{stubServer: stubServer{alive: map[string]bool{}}, argv: map[string][]string{}}
	d.lifecycle().Server = srv
	for account, want := range map[string]string{
		"work": "'CLAUDE_CONFIG_DIR=" + filepath.Join(user, ".claude-work") + "'",
		"":     "'-u' 'CLAUDE_CONFIG_DIR'",
	} {
		id, err := d.Create(controller.CreateOpts{Dir: t.TempDir(), Tool: "claude", Account: account})
		if err != nil {
			t.Fatalf("account %q: %v", account, err)
		}
		e := mustGet(t, d, id)
		argv := strings.Join(srv.argv[e.TmuxName], " ")
		if !strings.Contains(argv, want) || !strings.Contains(argv, "'--session-id' '"+e.SessionID+"'") {
			t.Errorf("account %q: Claude runs as %q, want %q in it", account, argv, want)
		}
		if account == "" && strings.Contains(argv, "CLAUDE_CONFIG_DIR=") {
			t.Errorf("the default account set CLAUDE_CONFIG_DIR: %q", argv)
		}
	}
}

// standIn points tmux at a script that keeps what it is asked and answers
// with sessions, on a test socket of its own. The real tmux never runs.
func standIn(t *testing.T, sessions ...string) (calls func() []string) {
	t.Helper()
	dir := t.TempDir()
	log, list := filepath.Join(dir, "calls"), filepath.Join(dir, "sessions")
	if err := os.WriteFile(list, []byte(strings.Join(sessions, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> " + log + "\n" +
		"case \"$*\" in *list-sessions*) cat " + list + " ;; esac\n" +
		"exit 0\n"
	bin := filepath.Join(dir, "tmux")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	oldBin, oldSocket := tmux.Bin, tmux.Socket
	tmux.Bin, tmux.Socket = bin, "agentsdeck-test-i06standin"+strconv.Itoa(os.Getpid())
	t.Cleanup(func() { tmux.Bin, tmux.Socket = oldBin, oldSocket })
	return func() []string {
		b, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

// The daemon's tmux server, as the launcher port: Has follows tmux's
// session list, and Start asks tmux for a new detached session by name, in
// the folder, running the command.
func TestTmuxServerAsksTmux(t *testing.T) {
	calls := standIn(t, "a-k3f9a2 1767000000", "a-m7q2xd 0")
	var s tmuxServer
	for name, want := range map[string]bool{"a-k3f9a2": true, "a-m7q2xd": true, "a-gone01": false} {
		if s.Has(name) != want {
			t.Errorf("Has(%s) = %v, want %v", name, !want, want)
		}
	}
	if got, running, err := s.List(); err != nil || !running || len(got) != 2 || !got["a-k3f9a2"] || !got["a-m7q2xd"] {
		t.Errorf("List() = %v, %v, %v", got, running, err)
	}
	dir := t.TempDir()
	if err := s.Start("a-n3w0n3", dir, []string{"AGENTSTERM_ID=n3w0n3"}, []string{"/bin/sh", "-lc", "exec claude"}); err != nil {
		t.Fatal(err)
	}
	socket := "-L " + tmux.Socket + " "
	var started bool
	for _, c := range calls() {
		if !strings.HasPrefix(c, socket) {
			t.Errorf("tmux asked without the deck's socket: %q", c)
		}
		if strings.HasPrefix(c, socket+"new-session -d -s a-n3w0n3 -c "+dir+" ") &&
			strings.Contains(c, "-e AGENTSTERM_ID=n3w0n3") && strings.HasSuffix(c, " /bin/sh -lc exec claude") {
			started = true
		}
	}
	if !started {
		t.Errorf("Start never asked for the session: %q", calls())
	}
}
