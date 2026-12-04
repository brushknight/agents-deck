package daemon

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/claude"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/proc"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

func TestAgentOfAncestors(t *testing.T) {
	// 900 (shell) -> 910 (claude, session s1) -> 920 (agentctl mcp)
	// 900 -> 930 (claude, a session no agent has) -> 940 (agentctl mcp)
	parent := map[int]int{900: 1, 910: 900, 920: 910, 930: 900, 940: 930, 950: 950}
	sessions := map[int]string{910: "s1", 930: "s9"}
	find := func(sid string) string {
		if sid == "s1" {
			return "lead01"
		}
		return ""
	}
	for pid, want := range map[int]string{920: "lead01", 910: "lead01", 940: "", 900: "", 950: "", 12345: ""} {
		if got := agentOfAncestors(pid, parent, sessions, find); got != want {
			t.Errorf("pid %d: %q, want %q", pid, got, want)
		}
	}
}

func TestAgentOfProcess(t *testing.T) {
	st := store.New("", "test", "0")
	st.Add(&store.Entry{SessionID: "5e55a000-0000-4000-8000-000000000001", A: model.Agent{ID: "lead01", Status: model.Idle}})
	d := &Daemon{Store: st}
	calls := 0
	old := processes
	processes = func() ([]proc.PS, error) {
		calls++
		return []proc.PS{{PID: 910, PPID: 900}, {PID: 920, PPID: 910}}, nil
	}
	defer func() { processes = old }()

	if got := d.AgentOfProcess(920); got != "" || calls != 0 {
		t.Errorf("no Claude sessions known: %q, ps ran %d times", got, calls)
	}
	d.setPeerSessions([]claude.Live{{PID: 910, SessionID: "5e55a000-0000-4000-8000-000000000001"}})
	if got := d.AgentOfProcess(921); got != "" {
		t.Errorf("unknown pid: %q", got)
	}
	if got := d.AgentOfProcess(920); got != "lead01" {
		t.Errorf("agentctl mcp under the agent's Claude: %q", got)
	}
	n := calls
	if got := d.AgentOfProcess(920); got != "lead01" || calls != n {
		t.Errorf("second call: %q, ps ran again (%d -> %d)", got, n, calls)
	}
}
