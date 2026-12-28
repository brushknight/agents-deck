package local

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// agentsRoutes: agentctl new, ls, history, resume, and the dashboard's
// login code.
func agentsRoutes(mux *http.ServeMux, deps func() Deps) {
	mux.HandleFunc("POST /local/agents", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		var body controller.CreateOpts
		if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "bad json")
			return
		}
		started, err := bus.Send[agentstart.LocalStartCommand, agentsvc.LocalStarted](d.OnSocket(r.Context()), d.Bus(),
			agentstart.LocalStartCommand{Opts: body, Caller: d.Caller})
		if err != nil {
			SocketErr(w, err)
			return
		}
		d.RecordTraffic("local", started.ID) // agentctl new
		httpapi.WriteJSON(w, http.StatusOK, map[string]string{"id": started.ID})
	})
	mux.HandleFunc("GET /local/agents", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		type row struct {
			SessionID string      `json:"sessionId"`
			Sim       bool        `json:"sim"`
			Agent     model.Agent `json:"agent"`
		}
		var out []row
		for _, a := range d.Agents() {
			if sid, sim, ok := d.Session(a.ID); ok {
				out = append(out, row{sid, sim, a})
			}
		}
		httpapi.WriteJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("GET /local/history", func(w http.ResponseWriter, r *http.Request) {
		httpapi.WriteJSON(w, http.StatusOK, deps().Controller.HistoryJSON())
	})
	mux.HandleFunc("POST /local/resume", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			SessionID string `json:"sessionId"`
			Cwd       string `json:"cwd"`
			Title     string `json:"title"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, "bad json")
			return
		}
		id, err := deps().Controller.ResumeSession(body.SessionID, body.Cwd, body.Title)
		if err != nil {
			httpapi.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]string{"id": id})
	})
	mux.HandleFunc("POST /local/login-code", func(w http.ResponseWriter, r *http.Request) {
		httpapi.WriteJSON(w, http.StatusOK, map[string]string{"code": deps().LoginCode()})
	})
	// agentctl web --end-sessions: every browser logs in again.
	mux.HandleFunc("POST /local/web-sessions/end", func(w http.ResponseWriter, r *http.Request) {
		d, n := deps(), 0
		if d.EndWebSessions != nil {
			var err error
			if n, err = d.EndWebSessions(); err != nil {
				httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if d.Audit != nil {
			d.Audit.Log(devices.AuditEntry{Device: "local", Action: "web-sessions end", Status: http.StatusOK, Detail: strconv.Itoa(n) + " ended"})
		}
		httpapi.WriteJSON(w, http.StatusOK, map[string]int{"ended": n})
	})
}
