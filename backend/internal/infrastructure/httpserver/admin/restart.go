package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/restartget"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Restarter restarts agents on their own conversation, so their connectors
// and tools load again (daemon.Daemon, or demo.Demo with its simulated
// agents). A restart always resumes the agent's session; it never starts a
// new one. The routes send the agent service's restart commands
// (services/agent, restart_page.go) as the caller the listener checked.
type Restarter = controller.RestartLog

// restarts is Restarter as the agent service asks for it.
func (a *Admin) restarts() controller.RestartLog { return a.Restarter }

// restartAgent: POST /admin/v1/agents/{id}/restart {"force", "dry"}.
func (a *Admin) restartAgent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
		Dry   bool `json:"dry"`
	}
	m := agentrestart.AgentRestartPageCommand{AgentID: r.PathValue("id"), Caller: a.caller(r)}
	if bus.Check(m) == nil && a.Restarter != nil { // without restarts the answer is 501, the body unread
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body) // optional
	}
	m.Force, m.Dry = body.Force, body.Dry
	if res, ok := send[agentrestart.AgentRestartPageCommand, model.RestartResult](a, w, r, m); ok {
		writeJSON(w, restartCode(res), res)
	}
}

// restartStatus: GET /admin/v1/agents/{id}/restart, the agent's latest restart.
func (a *Admin) restartStatus(w http.ResponseWriter, r *http.Request) {
	q := restartget.RestartGetQuery{AgentID: r.PathValue("id"), Caller: a.caller(r)}
	if res, ok := ask[restartget.RestartGetQuery, model.RestartResult](a, w, r, q); ok {
		writeJSON(w, http.StatusOK, res)
	}
}

// restartIdle: POST /admin/v1/agents/restart-idle {"dry"}.
func (a *Admin) restartIdle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Dry bool `json:"dry"`
	}
	m := agentrestart.IdleRestartPageCommand{Caller: a.caller(r)}
	if bus.Check(m) == nil && a.Restarter != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
	}
	m.DryRun = body.Dry
	if res, ok := send[agentrestart.IdleRestartPageCommand, agentsvc.Idle](a, w, r, m); ok {
		writeJSON(w, http.StatusOK, res)
	}
}

// restartCode: 202 restarting, 200 a dry run, 409 skipped, 404 no such
// agent, 422 failed (no session to resume).
func restartCode(res model.RestartResult) int {
	switch res.Result {
	case model.RestartStarted:
		return http.StatusAccepted
	case model.RestartWould:
		return http.StatusOK
	case model.RestartSkipped:
		return http.StatusConflict
	}
	if res.Reason == "no such agent" {
		return http.StatusNotFound
	}
	return http.StatusUnprocessableEntity
}
