package admin

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/paircode"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/tokenchange"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/tokencreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mcpget"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
)

// The MCP tokens and the pairing codes are the device service's
// (services/device, page.go): every route here sends its query or command
// marked Local, as the caller the listener checked. A token's secret and a
// pairing code are in the answer that makes them, and nowhere else.

// MCPCommands are the `claude mcp add` lines for a token.
var MCPCommands = devicesvc.MCPCommands

// devicePage is the device service and what the page's calls need, as the
// fields are now.
func (a *Admin) devicePage() (*devicesvc.Service, devicesvc.Page) {
	return a.devices(), devicesvc.Page{MCPURL: a.MCPURL, Agentctl: a.agentctl(), PairInfo: a.PairInfo}
}

// mcpInfo is GET /admin/v1/mcp: the tokens (never their secrets) and where
// MCP clients connect.
func (a *Admin) mcpInfo(w http.ResponseWriter, r *http.Request) {
	if info, ok := ask[mcpget.MCPGetQuery, devicesvc.MCPInfo](a, w, r, mcpget.MCPGetQuery{Caller: a.caller(r)}); ok {
		writeJSON(w, http.StatusOK, info)
	}
}

// agentctl is how the stdio transport is started: this agentctl's full
// path, since Claude Code may not have ~/.local/bin on its PATH.
func (a *Admin) agentctl() string {
	if a.Exe == "" {
		return "agentctl"
	}
	return a.Exe
}

// mcpCreate is POST /admin/v1/mcp/tokens {"name", "scope"}: a new token,
// shown this once, with the commands that add it to Claude Code.
func (a *Admin) mcpCreate(w http.ResponseWriter, r *http.Request) {
	m := tokencreate.TokenCreateCommand{Body: r.Body, Caller: a.caller(r)}
	if made, ok := send[tokencreate.TokenCreateCommand, devicesvc.TokenMade](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, made)
	}
}

// mcpAction is POST /admin/v1/mcp/tokens/{name}/{action}: revoke (it stops
// working at once and stays listed) or remove (forgotten).
func (a *Admin) mcpAction(w http.ResponseWriter, r *http.Request) {
	m := tokenchange.TokenChangeCommand{Token: r.PathValue("name"), Do: r.PathValue("action"), Caller: a.caller(r)}
	if _, ok := send[tokenchange.TokenChangeCommand, struct{}](a, w, r, m); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// pair: POST /admin/v1/pair {"name", "scope"}: a one-time code a phone or
// panel trades for its own certificate on the network listener.
func (a *Admin) pair(w http.ResponseWriter, r *http.Request) {
	m := paircode.PairCodeCommand{Body: r.Body, Caller: a.caller(r)}
	if code, ok := send[paircode.PairCodeCommand, devicesvc.PairCode](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, code)
	}
}
