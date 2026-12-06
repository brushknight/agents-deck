package server

import (
	"net/http"
)

// AgentIDEnv is in the environment of every agent the deck starts, restarts
// or resumes: its deck id. agentctl mcp sends it with each call (AgentHeader).
const AgentIDEnv = "AGENTSDECK_AGENT_ID"

// AgentHeader carries the calling agent's deck id on MCP calls over the unix
// socket (agentctl mcp). It is a label for who sent a call, never a
// permission: the token's scope alone decides what the call may do.
const AgentHeader = "Agents-Deck-Agent"

// mcpSender is the agent an MCP call comes from, on the unix socket's
// /local/mcp only: by its deck id, its Claude session, or its working folder
// (matchCaller). "" for an unknown sender. The HTTP transport's headers are
// the same for every session, so its calls stay unknown.
func (s *Server) mcpSender(r *http.Request) string {
	if r.URL.Path != "/local/mcp" || s.Store == nil {
		return ""
	}
	return matchCaller(hintsOf(r), s.Store.Entries(), s.AgentOfProcess)
}
