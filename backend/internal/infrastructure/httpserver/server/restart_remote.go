package server

// Restarting another machine's agent (multi-node): agentctl restart and
// MCP restart_agent with an <id>@<tag> send the restart to the machine
// that runs it, over the node link (a NodeCall, never queued), and that
// machine runs it with who asked and their scope, at most the machine's
// own there. No listener takes a restart: it stays off the network for
// boards and phones, as the management API does.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// nodeCall is the handler of a call only another machine sends, by its
// route (the bus command machine.Service.Admit named for it).
func nodeCall(route string) (httpapi.Call, bool) {
	if route == (agentrestart.AgentRestartCommand{}).Name() {
		return restartFromMachine, true
	}
	return handoverCall(route)
}

// restartFromMachine: POST /v1/agents/<id>/restart from another machine,
// {"force", "dry"} (both optional). It answers as the management API does:
// the restart's result, 202 restarting, 200 a dry run, 409 skipped, 404 no
// such agent, 422 failed.
func restartFromMachine(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, body io.Reader) httpapi.Answer {
	var in struct {
		Force bool `json:"force"`
		Dry   bool `json:"dry"`
	}
	raw, _ := io.ReadAll(io.LimitReader(body, 4<<10+1))
	if len(raw) > 4<<10 || len(bytes.TrimSpace(raw)) > 0 && json.Unmarshal(raw, &in) != nil {
		return httpapi.BadBody(`a restart's body is {"force": true|false, "dry": true|false}`)
	}
	res, err := bus.Send[agentrestart.AgentRestartCommand, agentsvc.Restarted](ctx, b,
		agentrestart.AgentRestartCommand{AgentID: id, Force: in.Force, Dry: in.Dry, Caller: by})
	if err != nil {
		return httpapi.Acted(err)
	}
	return httpapi.Answer{Code: restartStatus(res.Result), Body: res.Result, Note: res.Result.Result}
}

// restartStatus is a restart result's status, as the management API
// gives it.
func restartStatus(res model.RestartResult) int {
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

// RestartOn is how this machine restarts another machine's agent (<id>@<tag>):
// over the node link, for the agent service and the management API; nil
// when this machine is in no workspace.
func (s *Server) RestartOn() agentsvc.RestartOn {
	if s.Node == nil {
		return nil
	}
	return s.restartOn
}

// restartOn restarts another machine's agent (<id>@<tag>) there, for by,
// and writes the forward's audit line. The result names the agent as this
// machine does, and its words, from the other machine, are cleaned.
func (s *Server) restartOn(ctx context.Context, by access.Caller, id string, force, dry bool) (model.RestartResult, error) {
	machine, a, err := s.machineService().Restart(ctx, by, id, force, dry)
	if s.Audit != nil {
		s.Audit.Log(auditForward(by, "POST", "/v1/agents/"+id+"/restart", machine, a.Code, err))
	}
	if err != nil {
		return model.RestartResult{}, err
	}
	var res model.RestartResult
	if json.Unmarshal(a.Body, &res) != nil || res.Result == "" {
		var e struct{ Error string }
		_ = json.Unmarshal(a.Body, &e)
		msg := machinerule.CleanWords(e.Error, 512)
		if msg == "" {
			msg = machine + " didn't say how the restart went"
		}
		if a.Code < 300 {
			a.Code = http.StatusBadGateway
		}
		return model.RestartResult{}, apperrors.Refuse(a.Code, msg)
	}
	res.ID = id
	res.Title = machinerule.CleanWords(res.Title, 256)
	res.Reason = machinerule.CleanWords(res.Reason, 512)
	res.Result = machinerule.CleanWords(res.Result, 32)
	if !strings.Contains(res.Reason, machine) && res.Reason != "" {
		res.Reason += " (on " + machine + ")"
	}
	return res, nil
}
