package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
)

// handover: POST /admin/v1/agents/{id}/handover {"folder", "account",
// "force", "yes"}: another machine's agent (<id>@<tag>) moves to this one;
// without a folder, "yes" confirms its project's folder here.
func (a *Admin) handover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Folder  string `json:"folder"`
		Account string `json:"account"`
		Force   bool   `json:"force"`
		Yes     bool   `json:"yes"`
	}
	m := agenthandover.MoveHereCommand{AgentID: r.PathValue("id"), Caller: a.caller(r)}
	if bus.Check(m) == nil {
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil && err != io.EOF {
			writeErr(w, http.StatusBadRequest, `a handover's body is {"folder", "account", "force", "yes"}, all optional`)
			return
		}
	}
	m.Folder, m.Account, m.Force, m.Yes = body.Folder, body.Account, body.Force, body.Yes
	if res, ok := send[agenthandover.MoveHereCommand, agentsvc.Moved](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, res)
	}
}
