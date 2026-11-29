package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// Restarter restarts agents on their own conversation, so their connectors
// and tools load again (daemon.Daemon, or demo.Demo with its simulated
// agents). A restart always resumes the agent's session; it never starts a
// new one.
type Restarter interface {
	Restart(id string, force, dry bool) model.RestartResult
	RestartIdle(dry bool) []model.RestartResult
	RestartStatus(id string) model.RestartResult
}

// restartAgent: POST /admin/v1/agents/{id}/restart {"force", "dry"}.
func (a *Admin) restartAgent(w http.ResponseWriter, r *http.Request) {
	if a.Restarter == nil {
		writeErr(w, http.StatusNotImplemented, "restarting agents isn't available here")
		return
	}
	var body struct {
		Force bool `json:"force"`
		Dry   bool `json:"dry"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body) // optional
	res := a.Restarter.Restart(r.PathValue("id"), body.Force, body.Dry)
	writeJSON(w, restartCode(res), res)
}

// restartStatus: GET /admin/v1/agents/{id}/restart, the agent's latest restart.
func (a *Admin) restartStatus(w http.ResponseWriter, r *http.Request) {
	if a.Restarter == nil {
		writeErr(w, http.StatusNotImplemented, "restarting agents isn't available here")
		return
	}
	res := a.Restarter.RestartStatus(r.PathValue("id"))
	if res.ID == "" {
		res = model.RestartResult{ID: r.PathValue("id")}
	}
	writeJSON(w, http.StatusOK, res)
}

// restartIdle: POST /admin/v1/agents/restart-idle {"dry"}.
func (a *Admin) restartIdle(w http.ResponseWriter, r *http.Request) {
	if a.Restarter == nil {
		writeErr(w, http.StatusNotImplemented, "restarting agents isn't available here")
		return
	}
	var body struct {
		Dry bool `json:"dry"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
	writeJSON(w, http.StatusOK, map[string]any{"results": a.Restarter.RestartIdle(body.Dry)})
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
