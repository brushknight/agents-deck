package server

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mcp"
)

// MCP (infrastructure/mcp) and Deck Link's commands (infrastructure/decklink)
// run over this server, as the app wires them (Handlers.mcp,
// decklink.ServerDeck). These tests drive them through the names they had
// when both lived here.

type (
	mcpArgs     = map[string]any
	mcpAgentRow = mcp.AgentRow
)

const (
	AgentHeader   = mcp.AgentHeader
	SessionHeader = mcp.SessionHeader
	MCPProtocol   = mcp.MCPProtocol
)

// JSON-RPC's error codes, as MCP answers them.
const (
	rpcParse     = -32700
	rpcInvalid   = -32600
	rpcNoMethod  = -32601
	rpcBadParams = -32602
)

var mcpTools = mcp.Tools()

// mcpOf is the MCP server the app serves over s.
func mcpOf(s *Server) *mcp.Server { return (&Handlers{Server: s}).mcp() }

// ServeMCP is POST /mcp and POST /local/mcp over s.
func (s *Server) ServeMCP(w http.ResponseWriter, r *http.Request) { mcpOf(s).ServeMCP(w, r) }

type mcpToolFunc func(s *Server, who devices.Device, a mcpArgs) (string, error)

// tool runs the MCP tool name over s, as tools/call does.
func tool(name string) mcpToolFunc {
	return func(s *Server, who devices.Device, a mcpArgs) (string, error) { return mcpOf(s).CallTool(who, name, a) }
}

var mcpToolFuncs = func() map[string]mcpToolFunc {
	m := map[string]mcpToolFunc{}
	for _, t := range mcp.Tools() {
		m[t.Name] = tool(t.Name)
	}
	return m
}()

var (
	toolListAgents    = tool("list_agents")
	toolSendPrompt    = tool("send_prompt")
	toolInterrupt     = tool("interrupt")
	toolStartAgent    = tool("start_agent")
	toolGetHierarchy  = tool("get_hierarchy")
	toolLinkAgents    = tool("link_agents")
	toolUnlinkAgents  = tool("unlink_agents")
	toolSetRank       = tool("set_rank")
	toolSetProject    = tool("set_project")
	toolCreateProject = tool("create_project")
	toolRestartAgent  = tool("restart_agent")
)

// BoardCall runs board d's command or query m over s, as its Deck Link
// session does.
func (s *Server) BoardCall(d devices.Device, m bus.Message, body any) (int, []byte) {
	return decklink.ServerDeck{S: s}.Call(d, m, body)
}

// BoardRead answers board d's read of route over s.
func (s *Server) BoardRead(d devices.Device, route string) (int, []byte) {
	return decklink.ServerDeck{S: s}.Read(d, route)
}
