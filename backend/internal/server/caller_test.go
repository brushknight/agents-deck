package server

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/queue"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// Made-up agents: two live ones in one folder, one alone in its folder, one
// exited in a folder of its own, and one on another machine.
func callerAgents() []store.Entry {
	return []store.Entry{
		{SessionID: "5e55a000-0000-4000-8000-000000000001", A: model.Agent{ID: "lead01", Status: model.Idle, Cwd: "/work/garden"}},
		{SessionID: "5e55a000-0000-4000-8000-000000000002", A: model.Agent{ID: "pair01", Status: model.Running, Cwd: "/work/shared"}},
		{SessionID: "5e55a000-0000-4000-8000-000000000003", A: model.Agent{ID: "pair02", Status: model.Waiting, Cwd: "/work/shared/"}},
		{SessionID: "5e55a000-0000-4000-8000-000000000004", A: model.Agent{ID: "gone01", Status: model.Exited, Cwd: "/work/old"}},
		{SessionID: "5e55a000-0000-4000-8000-000000000005", A: model.Agent{ID: "far001@b2", Status: model.Idle, Cwd: "/work/far"}},
	}
}

func TestMatchCaller(t *testing.T) {
	byPID := func(pid int) string {
		switch pid {
		case 4242:
			return "pair02"
		case 4343:
			return "nobody"
		}
		return ""
	}
	for _, c := range []struct {
		name string
		h    callerHints
		want string
	}{
		{"id", callerHints{Agent: "pair01", Cwd: "/work/garden"}, "pair01"},
		{"unknown id falls through to the folder", callerHints{Agent: "zzz999", Cwd: "/work/garden"}, "lead01"},
		{"another machine's id", callerHints{Agent: "far001@b2"}, ""},
		{"session", callerHints{Session: "5e55a000-0000-4000-8000-000000000003", Cwd: "/work/garden"}, "pair02"},
		{"process", callerHints{PID: 4242, Cwd: "/work/garden"}, "pair02"},
		{"process names no agent", callerHints{PID: 4343}, ""},
		{"unique folder", callerHints{Cwd: "/work/garden"}, "lead01"},
		{"shared folder is ambiguous", callerHints{Cwd: "/work/shared"}, ""},
		{"exited agent's folder", callerHints{Cwd: "/work/old"}, ""},
		{"another machine's folder", callerHints{Cwd: "/work/far"}, ""},
		{"nothing known", callerHints{}, ""},
	} {
		if got := matchCaller(c.h, callerAgents(), byPID); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Without a process lookup the pid is ignored.
	if got := matchCaller(callerHints{PID: 4242}, callerAgents(), nil); got != "" {
		t.Errorf("no lookup: %q", got)
	}
}

func TestHintsOf(t *testing.T) {
	r, _ := http.NewRequest("POST", "http://agentd/local/mcp", nil)
	r.Header.Set(SessionHeader, "5e55a000-0000-4000-8000-000000000001")
	r.Header.Set(CwdHeader, "/work/garden/./sub/..")
	if h := hintsOf(r); h.Session != "5e55a000-0000-4000-8000-000000000001" || h.Cwd != "/work/garden" || h.PID != 0 {
		t.Errorf("hints %+v", h)
	}
	for _, bad := range [][2]string{{SessionHeader, "a b"}, {SessionHeader, strings.Repeat("a", 200)}, {CwdHeader, "work/garden"}, {CwdHeader, "/" + strings.Repeat("a", 5000)}} {
		r, _ := http.NewRequest("POST", "http://agentd/local/mcp", nil)
		r.Header.Set(bad[0], bad[1])
		if h := hintsOf(r); h.Session != "" || h.Cwd != "" {
			t.Errorf("%s %.20q kept: %+v", bad[0], bad[1], h)
		}
	}
}

// Over a real unix socket the service reads the caller's pid (here this test
// process) and asks AgentOfProcess which agent it runs under.
func TestMCPSenderByProcess(t *testing.T) {
	if !supportsPeerPID() {
		t.Skip("no peer pid on this system")
	}
	s, _, tok := newMCPServer(t)
	s.Queue = queue.Open(filepath.Join(t.TempDir(), "queue.json"))
	s.AgentOfProcess = func(pid int) string {
		if pid == os.Getpid() {
			return "ask"
		}
		return ""
	}
	dir, err := os.MkdirTemp("", "cl")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s.UnixHandler(nil), ConnContext: withConn}
	go srv.Serve(l)
	defer srv.Close()

	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	req, _ := http.NewRequest("POST", "http://agentd/local/mcp", strings.NewReader(call("send_prompt", map[string]any{"agent_id": "busy", "text": "check the tests", "mode": "queue"})))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok["doer"])
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	items := s.Queue.List("busy")
	if len(items) == 0 || items[len(items)-1].By != "mcp:doer/ask" {
		t.Errorf("queued by %+v, want mcp:doer/ask", items)
	}
}
