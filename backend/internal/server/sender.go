package server

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// AgentIDEnv is in the environment of every agent the deck starts, restarts
// or resumes: its deck id. agentctl mcp sends it with each call (AgentHeader).
const AgentIDEnv = "AGENTSDECK_AGENT_ID"

// AgentHeader carries the calling agent's deck id on MCP calls over the unix
// socket (agentctl mcp). It is a label for who sent a call, never a
// permission: the token's scope alone decides what the call may do.
const AgentHeader = "Agents-Deck-Agent"

// SessionIDEnv is the Claude session id Claude Code puts in the environment
// of the processes it starts; agentctl mcp sends it with each call
// (SessionHeader), so sessions the deck didn't start get a sender too.
const (
	SessionIDEnv  = "CLAUDE_CODE_SESSION_ID"
	SessionHeader = "Agents-Deck-Session"
)

var sessionRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// mcpSender is the agent an MCP call comes from, on the unix socket's
// /local/mcp only: the one of this machine's agents with the id in
// AgentHeader, else the one following the Claude session in SessionHeader.
// Anything else is ignored ("": an unknown sender). A label, never a
// permission: the token's scope alone decides what the call may do.
func (s *Server) mcpSender(r *http.Request) string {
	if r.URL.Path != "/local/mcp" || s.Store == nil {
		return ""
	}
	if id := r.Header.Get(AgentHeader); model.ValidID(id) && !strings.Contains(id, "@") {
		if _, ok := s.Store.Get(id); ok {
			return id
		}
	}
	if sid := r.Header.Get(SessionHeader); sessionRe.MatchString(sid) {
		if id := s.Store.FindBySession(sid); id != "" && !strings.Contains(id, "@") {
			return id
		}
	}
	return ""
}
