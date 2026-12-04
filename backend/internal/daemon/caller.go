package daemon

import (
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/proc"
)

// Who sent an MCP call over agentctl mcp, when its environment didn't say:
// the service reads the caller's pid from the unix socket, and this walks its
// parent processes up to a Claude process the deck knows (from `claude agents
// --json`, peers.go). The kernel says which process connected and the deck
// reads the process tree itself, so a caller can't name another agent this
// way. Never a permission: the token's scope alone decides what a call may do.

const (
	callerFor   = time.Minute // how long a pid's answer is kept (agentctl mcp lives as long as its session)
	callerDepth = 16          // parents walked at most
	callerMax   = 256         // pids remembered
)

type callerCache struct {
	mu   sync.Mutex
	seen map[int]callerSeen
}

type callerSeen struct {
	agent string
	at    time.Time
}

// processes lists every process (pid and parent). A variable for tests.
var processes = proc.Processes

// AgentOfProcess is the agent whose Claude process is pid or one of its
// parents, "" for none (server.Server.AgentOfProcess).
func (d *Daemon) AgentOfProcess(pid int) string {
	if pid <= 1 {
		return ""
	}
	now := time.Now()
	c := &d.callers
	c.mu.Lock()
	if s, ok := c.seen[pid]; ok && now.Sub(s.at) < callerFor {
		c.mu.Unlock()
		return s.agent
	}
	c.mu.Unlock()

	d.peers.mu.Lock()
	sessions := d.peers.sessions
	d.peers.mu.Unlock()
	if len(sessions) == 0 {
		return "" // no Claude process known yet: ask again next time
	}
	list, err := processes()
	if err != nil {
		return ""
	}
	parent := make(map[int]int, len(list))
	for _, p := range list {
		parent[p.PID] = p.PPID
	}
	agent := agentOfAncestors(pid, parent, sessions, d.Store.FindBySession)

	c.mu.Lock()
	if c.seen == nil || len(c.seen) >= callerMax {
		c.seen = map[int]callerSeen{}
	}
	c.seen[pid] = callerSeen{agent, now}
	c.mu.Unlock()
	return agent
}

// agentOfAncestors walks from pid up its parents to the first one that runs
// a Claude session an agent has: that agent, or "".
func agentOfAncestors(pid int, parent map[int]int, sessions map[int]string, bySession func(string) string) string {
	for i := 0; i < callerDepth && pid > 1; i++ {
		if sid := sessions[pid]; sid != "" {
			return bySession(sid) // the nearest Claude process decides, found or not
		}
		next, ok := parent[pid]
		if !ok || next == pid {
			return ""
		}
		pid = next
	}
	return ""
}
