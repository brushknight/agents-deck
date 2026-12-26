package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// DeckCalls are the API's calls for a whole machine that also go to
// another machine (the forward rule's DeckCall): start an agent, and bring
// back lost agents. Like Calls, their routes on the listeners and a call
// another machine sent both run them.
var DeckCalls = map[string]httpapi.Call{
	"POST /v1/agents":  startCall,
	"POST /v1/restore": restoreCall,
}

// startCall is POST /v1/agents: start an agent in a folder or a project,
// here or on another machine of the workspace ("machine"). It answers 202
// with the agent's id (<id>@<tag> on another machine) once it started;
// the first prompt goes in after the answer, once the agent is ready.
func startCall(ctx context.Context, b *bus.Bus, by access.Caller, _, _ string, body io.Reader) httpapi.Answer {
	var in struct {
		Project string `json:"project"`
		Folder  string `json:"folder"`
		Tool    string `json:"tool"`
		Account string `json:"account"`
		Title   string `json:"title"`
		Prompt  string `json:"prompt"`
		Machine string `json:"machine"`
	}
	raw, _ := io.ReadAll(io.LimitReader(body, apperrors.StartBodyMax+1))
	// No body at all reads as {}: the scope check comes first, then the
	// start says what it needs.
	if len(raw) > apperrors.StartBodyMax || (len(raw) > 0 && json.Unmarshal(raw, &in) != nil) {
		return httpapi.BadBody(apperrors.StartBodyHelp)
	}
	s, err := bus.Send[agentstart.AgentStartCommand, agentsvc.Started](ctx, b, agentstart.AgentStartCommand{
		Project: in.Project, Folder: in.Folder, Tool: in.Tool, Account: in.Account, Title: in.Title,
		Prompt: in.Prompt, Machine: in.Machine, SendFirst: true, Caller: by})
	if err != nil {
		return httpapi.Acted(err)
	}
	out := map[string]any{"id": s.ID, "tool": s.Tool, "folder": s.Folder, "prompted": s.Prompted}
	if s.Project != "" {
		out["project"] = s.Project
	}
	note := "started " + s.ID
	if s.Machine != "" {
		out["machine"] = s.Machine
		note += " on " + s.Machine
	}
	if s.Why != "" {
		out["why"] = s.Why
		note += " (" + s.Why + ")"
	}
	return httpapi.Answer{Code: http.StatusAccepted, Body: out, Note: note}
}

// restoreCall is POST /v1/restore: bring back the listed agents lost with
// the tmux server, or every one of this machine's. Another machine's
// agents (<id>@<tag>) come back there.
func restoreCall(ctx context.Context, b *bus.Bus, by access.Caller, _, _ string, body io.Reader) httpapi.Answer {
	var in struct {
		IDs []string `json:"ids"`
	}
	// The body is optional, but one past the limit is refused: cut short,
	// its list would read as none, and none restores every lost agent.
	raw, _ := io.ReadAll(io.LimitReader(body, apperrors.RestoreBodyMax+1))
	if len(raw) > apperrors.RestoreBodyMax {
		return httpapi.BadBody(apperrors.RestoreBodyHelp)
	}
	_ = json.NewDecoder(bytes.NewReader(raw)).Decode(&in) // optional
	res, err := bus.Send[sessionsrestore.SessionsRestoreCommand, any](ctx, b,
		sessionsrestore.SessionsRestoreCommand{IDs: in.IDs, Caller: by})
	if err != nil {
		return httpapi.Acted(err)
	}
	return httpapi.Answer{Code: http.StatusOK, Body: map[string]any{"results": res}}
}
