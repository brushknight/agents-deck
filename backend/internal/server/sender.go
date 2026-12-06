package server

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/teams"
)

// AgentIDEnv is in the environment of every agent the deck starts, restarts
// or resumes: its deck id. agentctl mcp sends it with each call (AgentHeader).
const AgentIDEnv = "AGENTSDECK_AGENT_ID"

// AgentHeader carries the calling agent's deck id on MCP calls over the unix
// socket (agentctl mcp). It is a label for who sent a call, never a
// permission: the token's scope alone decides what the call may do.
const AgentHeader = "Agents-Deck-Agent"

// mcpSender is the agent an MCP call says it comes from: the id in
// AgentHeader, on the unix socket's /local/mcp only, when it is one of this
// machine's agents. Anything else is ignored ("": an unknown sender).
func (s *Server) mcpSender(r *http.Request) string {
	if r.URL.Path != "/local/mcp" || s.Store == nil {
		return ""
	}
	id := r.Header.Get(AgentHeader)
	if !teams.ValidID(id) {
		return ""
	}
	if _, ok := s.Store.Get(id); !ok {
		return ""
	}
	return id
}
