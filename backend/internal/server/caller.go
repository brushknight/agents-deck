package server

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/teams"
)

// Which agent an MCP call over agentctl mcp comes from (docs/mcp.md, "Which
// agent sent a call"). Every signal is a label for the agent map, the queue's
// "by" and the audit log, never a permission: the token's scope alone decides
// what a call may do.

// SessionHeader carries the caller's Claude session id (CLAUDE_CODE_SESSION_ID
// in agentctl mcp's environment), and CwdHeader its working folder.
const (
	SessionHeader = "Agents-Deck-Session"
	CwdHeader     = "Agents-Deck-Cwd"
)

// SessionIDEnv is the Claude session id Claude Code puts in the environment
// of the processes it starts.
const SessionIDEnv = "CLAUDE_CODE_SESSION_ID"

// LegacyAgentIDEnv is the agent id older decks set (and every deck still
// does): agentctl mcp falls back to it when AgentIDEnv is missing, as in an
// agent started before AgentIDEnv existed and still running.
const LegacyAgentIDEnv = "AGENTSTERM_ID"

var sessionRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// callerHints is what is known about the process that made a call.
type callerHints struct {
	Agent   string // the deck id it says it has (AgentHeader)
	Session string // its Claude session id (SessionHeader)
	Cwd     string // its working folder (CwdHeader), cleaned; "" for none
	PID     int    // the process on the other end of the unix socket, as the kernel says (0: unknown)
}

// matchCaller is the agent a call comes from, among this machine's agents,
// trying the signals in order: the agent id, the Claude session (the one the
// caller names, then the one whose Claude process is an ancestor of the
// caller's process), then the working folder, when exactly one live agent
// works in it. "" when nothing fits: an unknown sender.
func matchCaller(h callerHints, agents []store.Entry, agentOfPID func(int) string) string {
	local := func(id string) bool { return id != "" && !strings.Contains(id, "@") }
	byID := map[string]bool{}
	for _, e := range agents {
		if local(e.A.ID) {
			byID[e.A.ID] = true
		}
	}
	// 1. The deck id the deck gave the agent when it started it.
	if teams.ValidID(h.Agent) && byID[h.Agent] {
		return h.Agent
	}
	// 2. The Claude session: named by the caller...
	if sessionRe.MatchString(h.Session) {
		if id := only(agents, func(e store.Entry) bool { return local(e.A.ID) && e.SessionID == h.Session }); id != "" {
			return id
		}
	}
	// ...or seen by the deck: the agent whose Claude process started the caller.
	if h.PID > 0 && agentOfPID != nil {
		if id := agentOfPID(h.PID); byID[id] {
			return id
		}
	}
	// 3. The working folder, when it is exactly one live agent's.
	if h.Cwd != "" {
		return only(agents, func(e store.Entry) bool {
			return local(e.A.ID) && e.A.Status != model.Exited && e.A.Cwd != "" && filepath.Clean(e.A.Cwd) == h.Cwd
		})
	}
	return ""
}

// only is the id of the one agent that fits, "" for none or more than one.
func only(agents []store.Entry, fits func(store.Entry) bool) string {
	found := ""
	for _, e := range agents {
		if !fits(e) {
			continue
		}
		if found != "" {
			return ""
		}
		found = e.A.ID
	}
	return found
}

// hintsOf reads a call's hints: its headers (dropped when malformed) and the
// pid of the process on the other end of the unix socket.
func hintsOf(r *http.Request) callerHints {
	h := callerHints{Agent: strings.TrimSpace(r.Header.Get(AgentHeader)), Session: strings.TrimSpace(r.Header.Get(SessionHeader))}
	if !sessionRe.MatchString(h.Session) {
		h.Session = ""
	}
	if cwd := r.Header.Get(CwdHeader); len(cwd) <= 4096 && filepath.IsAbs(cwd) && !strings.ContainsAny(cwd, "\x00\r\n") {
		h.Cwd = filepath.Clean(cwd)
	}
	if c, ok := r.Context().Value(connKey{}).(net.Conn); ok {
		h.PID = peerPID(c)
	}
	return h
}

// connKey keeps a request's connection in its context (ServeUnix), so the
// caller's pid can be read from the socket.
type connKey struct{}

func withConn(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}
