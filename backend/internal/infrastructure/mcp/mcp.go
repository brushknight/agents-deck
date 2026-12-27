package mcp

// MCP: the deck as a Model Context Protocol server, so one agent can run
// the others (docs/mcp.md). JSON-RPC 2.0 by hand over Streamable HTTP
// (POST /mcp on the loopback listener; POST /local/mcp on the unix socket
// for `agentctl mcp`, the stdio transport). Both need an MCP token, and
// every tool builds a command or query and sends it on the bus as the
// token's identity (mcp_calls.go): the same scope check, services and audit
// log as a paired device.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/agentget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// MCPProtocol is the protocol version this server speaks; MCPProtocols are
// the ones it accepts from a client (and then answers with).
const MCPProtocol = "2025-06-18"

var MCPProtocols = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// mcpMaxBody caps one request (a prompt is at most 4000 bytes).
const mcpMaxBody = 64 << 10

// NoTokenHelp is what a request without a valid token is told.
const NoTokenHelp = "agents deck MCP needs a token: create one in Settings, MCP (or run `agentctl mcp token create <name>`), then send it as `Authorization: Bearer <token>` (HTTP) or in AGENTSDECK_MCP_TOKEN (agentctl mcp)"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// JSON-RPC error codes.
const (
	rpcParse          = -32700
	rpcInvalid        = -32600
	rpcNoMethod       = -32601
	rpcBadParams      = -32602
	rpcUnauthorized   = -32001 // implementation-defined: no valid token
	rpcNullID         = "null"
	bearerPrefix      = "bearer "
	mcpAllowedMethods = "POST"
)

// ServeMCP is POST /mcp (loopback) and POST /local/mcp (unix socket).
func (s *Server) ServeMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", mcpAllowedMethods)
		writeError(w, http.StatusMethodNotAllowed, "the MCP endpoint takes POST only (no server-sent stream)")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "can't read the request")
		return
	}
	if len(body) > mcpMaxBody {
		writeRPC(w, http.StatusRequestEntityTooLarge, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage(rpcNullID),
			Error: &rpcError{rpcInvalid, "the request is larger than 64 KB"}})
		return
	}
	tok, ok := s.mcpToken(r)
	if !ok {
		time.Sleep(300 * time.Millisecond) // slow down guessing
		w.Header().Set("WWW-Authenticate", `Bearer realm="agents-deck"`)
		writeRPC(w, http.StatusUnauthorized, rpcResponse{JSONRPC: "2.0", ID: firstID(body),
			Error: &rpcError{rpcUnauthorized, s.noTokenHelp(r)}})
		return
	}
	s.d().Tokens.Used(tok.Name)
	who := tok.Identity()
	// mcp:<token>/<agent id>: the queue's "by" and the audit log name the
	// agent too. Only the name changes, never the scope.
	who.As = access.Token(tok.Name, s.mcpSender(r))
	who.Name = who.As.String()

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			writeRPC(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage(rpcNullID), Error: &rpcError{rpcParse, "parse error"}})
			return
		}
		if len(batch) == 0 {
			writeRPC(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage(rpcNullID), Error: &rpcError{rpcInvalid, "empty batch"}})
			return
		}
		var out []rpcResponse
		for _, one := range batch {
			if resp, ok := s.mcpOne(who, one); ok {
				out = append(out, resp)
			}
		}
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeRPC(w, http.StatusOK, out)
		return
	}
	resp, ok := s.mcpOne(who, trimmed)
	if !ok {
		w.WriteHeader(http.StatusAccepted) // a notification: nothing to answer
		return
	}
	writeRPC(w, http.StatusOK, resp)
}

// mcpToken is the active token the request carries.
func (s *Server) mcpToken(r *http.Request) (devices.Token, bool) {
	if s.d().Tokens == nil {
		return devices.Token{}, false
	}
	h := r.Header.Get("Authorization")
	if len(h) <= len(bearerPrefix) || !strings.EqualFold(h[:len(bearerPrefix)], bearerPrefix) {
		return devices.Token{}, false
	}
	return s.d().Tokens.Check(h[len(bearerPrefix):])
}

// noTokenHelp is what a request without a working token is told: that its
// token was revoked, when, how and what to do, or NoTokenHelp.
func (s *Server) noTokenHelp(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if s.d().Tokens == nil || len(h) <= len(bearerPrefix) || !strings.EqualFold(h[:len(bearerPrefix)], bearerPrefix) {
		return NoTokenHelp
	}
	t, ok := s.d().Tokens.Revoked(h[len(bearerPrefix):])
	if !ok {
		return NoTokenHelp
	}
	return RevokedHelp(t)
}

// RevokedHelp tells whoever sends revoked token t that it was revoked, and
// where to get a new one.
func RevokedHelp(t devices.Token) string {
	when := ""
	if !t.RevokedAt.IsZero() {
		when = " on " + t.RevokedAt.Local().Format("2 Jan 2006")
	}
	how := ""
	switch t.RevokedBy {
	case "web":
		how = " in Settings, MCP"
	case "local":
		how = " with agentctl on the deck's computer"
	}
	return "agents deck MCP: this token (" + t.Name + ") was revoked" + when + how + ", so it no longer works. " +
		"Ask whoever runs the deck for a new one: Settings, MCP (or `agentctl mcp token create <name>`) on the deck's computer, " +
		"then send it as `Authorization: Bearer <token>` (HTTP) or in AGENTSDECK_MCP_TOKEN (agentctl mcp)"
}

// firstID is the id of a single request, for an error answered before it is
// read properly (null when there is none).
func firstID(body []byte) json.RawMessage {
	var req rpcRequest
	if json.Unmarshal(body, &req) == nil && len(req.ID) > 0 {
		return req.ID
	}
	return json.RawMessage(rpcNullID)
}

func writeRPC(w http.ResponseWriter, code int, v any) {
	writeJSON(w, code, v)
}

// mcpOne answers one JSON-RPC message; ok is false for a notification.
func (s *Server) mcpOne(who devices.Device, raw json.RawMessage) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: json.RawMessage(rpcNullID), Error: &rpcError{rpcParse, "parse error"}}, true
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		id := req.ID
		if len(id) == 0 {
			id = json.RawMessage(rpcNullID)
		}
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{rpcInvalid, `not a JSON-RPC 2.0 request ("jsonrpc": "2.0" and a "method")`}}, true
	}
	if len(req.ID) == 0 || string(req.ID) == rpcNullID && strings.HasPrefix(req.Method, "notifications/") {
		return rpcResponse{}, false // notifications/initialized, notifications/cancelled …: nothing to do
	}
	res, rerr := s.mcpMethod(who, req)
	if rerr != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rerr}, true
	}
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res}, true
}

func (s *Server) mcpMethod(who devices.Device, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := MCPProtocol
		for _, v := range MCPProtocols {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "agents-deck", "title": "agents deck", "version": s.version()},
			"instructions": "agents deck runs coding agents (Claude Code, Codex) on this computer. Use list_agents to see them, " +
				"send_prompt to give an idle agent a task (mode queue: a busy one gets it when its turn ends), answer when one waits on a question, interrupt to stop a turn, " +
				"and start_agent to start a new agent in a folder. Your token's scope: " + string(who.Scope) + ".",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{rpcBadParams, `tools/call needs {"name", "arguments"}`}
		}
		tool, ok := mcpToolFuncs[p.Name]
		if !ok {
			return nil, &rpcError{rpcBadParams, "no tool named " + p.Name + " (see tools/list)"}
		}
		args := map[string]any{}
		if len(p.Arguments) > 0 && string(p.Arguments) != rpcNullID {
			if err := json.Unmarshal(p.Arguments, &args); err != nil {
				return nil, &rpcError{rpcBadParams, "arguments must be an object"}
			}
		}
		text, err := tool(s, who, mcpArgs(args))
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(text, false), nil
	}
	return nil, &rpcError{rpcNoMethod, "method not found: " + req.Method}
}

func (s *Server) version() string {
	if s.d().Store == nil {
		return ""
	}
	return s.DeckModel().Snapshot().Server.Version
}

func toolResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": isErr}
}

// ---- arguments -----------------------------------------------------------------

type mcpArgs map[string]any

func (a mcpArgs) str(k string) string {
	v, _ := a[k].(string)
	return strings.TrimSpace(v)
}

func (a mcpArgs) need(k string) (string, error) {
	if v := a.str(k); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%s is required", k)
}

func (a mcpArgs) flag(k string) bool {
	v, _ := a[k].(bool)
	return v
}

// ---- tools ---------------------------------------------------------------------

// Tool is one of the tools tools/list gives.
type Tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

var agentIDProp = prop("string", "The agent's id from list_agents (6 characters, e.g. k3f9a2).")

var mcpTools = []Tool{
	{Name: "list_agents", Title: "List agents",
		Description: "Every agent on the deck, compact: id, title, folder, tool, where it runs, status (starting, running, waiting, idle, error, exited), " +
			"what it is doing, the question it waits on (with option keys to pass to answer), context use, working subagents, " +
			"queued (prompts waiting for its turn to end), acceptsPrompts (whether send_prompt can reach it), project (its project: the one its folder is in, unless set with set_project), " +
			"rank (0 to 100) and links (the agents it is linked with, below, at the same rank or above; get_hierarchy shows the tree). " +
			"Pass project (a project's name or id) to list only that project's agents. Start here, and call again to follow progress.",
		InputSchema: schema(nil, map[string]any{"project": prop("string", "Only agents in this project: its name (any case) or its id.")}), Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "get_agent", Title: "Get an agent",
		Description: "Everything about one agent: status, its last prompt, current activity, the full waiting question (detail and options), " +
			"working subagents, queued prompts (how many; list_queue lists them), tokens, cost, model, branch and folder.",
		InputSchema: schema([]string{"agent_id"}, map[string]any{"agent_id": agentIDProp}), Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "send_prompt", Title: "Send a prompt",
		Description: "Types a task into the agent's session and presses Enter, as if you typed it there. Works for agents the deck started " +
			"and agents in herdr, cmux or Orca (acceptsPrompts true); sessions started by hand in another terminal are read-only. " +
			"mode queue (the default) types it in at once when the agent is idle, else keeps it and types it in when the agent's turn ends (status idle), " +
			"one queued prompt per turn, in order, like typing several prompts one after another in its chat. " +
			"Queued prompts wait while the agent asks a question: answer it, and the queue goes on after that turn. " +
			"mode type types it in now even while the agent works, so the tool's own queue takes it, as when you type ahead in its chat " +
			"(Claude Code reads it at its next step, during the current turn; refused while the agent asks a question). " +
			"mode now refuses while the agent is working or waiting on a question; mode interrupt presses Esc first to stop it. " +
			"The result says sent, or queued with its queue_id. Text is at most 4000 bytes; newlines are kept as part of the prompt.",
		InputSchema: schema([]string{"agent_id", "text"}, map[string]any{
			"agent_id": agentIDProp,
			"text":     prop("string", "The prompt, as you would type it to the agent."),
			"mode": map[string]any{"type": "string", "enum": []string{"queue", "type", "now", "interrupt"},
				"description": "queue (default): now if idle, else when its turn ends (the deck holds it). type: typed in now even while it works (the agent's own queue holds it). now: only when the agent is idle. interrupt: stop its turn (Esc), then type."},
			"queue_position": map[string]any{"type": "string", "enum": []string{"back", "front"},
				"description": "mode queue: back (default) waits behind prompts queued earlier; front goes next."},
			"interrupt": prop("boolean", "Same as mode interrupt (kept for older clients). Default false."),
		})},
	{Name: "list_queue", Title: "List queued prompts",
		Description: "The prompts queued for an agent (send_prompt with mode queue), next first: queue_id, text, who queued it and when.",
		InputSchema: schema([]string{"agent_id"}, map[string]any{"agent_id": agentIDProp}), Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "cancel_queued", Title: "Cancel a queued prompt",
		Description: "Takes a queued prompt back before it is typed in. Take queue_id from send_prompt or list_queue.",
		InputSchema: schema([]string{"agent_id", "queue_id"}, map[string]any{
			"agent_id": agentIDProp,
			"queue_id": prop("string", "The queued prompt's id (q and 6 characters)."),
		})},
	{Name: "answer", Title: "Answer a question",
		Description: "Answers the question or permission prompt an agent waits on (status waiting) by picking one of its options. " +
			"Take prompt_id and the option key from list_agents or get_agent; a stale prompt_id is refused, so read again and retry.",
		InputSchema: schema([]string{"agent_id", "prompt_id", "key"}, map[string]any{
			"agent_id":  agentIDProp,
			"prompt_id": prop("string", "waiting.promptId of the agent (changes with every new question)."),
			"key":       prop("string", "The key of the option to pick, e.g. \"1\"."),
		})},
	{Name: "interrupt", Title: "Interrupt an agent",
		Description: "Presses Esc in the agent's session: stops its current turn (and closes a question unanswered). The agent stays, idle.",
		InputSchema: schema([]string{"agent_id"}, map[string]any{"agent_id": agentIDProp})},
	{Name: "start_agent", Title: "Start an agent",
		Description: "Starts a new agent on the deck, in a project (in its first folder, or the folder you pick, with the project's tool and account) " +
			"or in any folder, and (with prompt) waits until it is ready and gives it " +
			"that first task. If it asks something first (trust this folder?), the result shows the question and the prompt waits in the agent's queue (queued): answer it and the prompt goes in once the agent is idle. " +
			"With machine, it starts on that machine of the workspace (folder is then a folder there); a project with no folder on this computer starts on a machine that has one. " +
			"An agent on another machine gets its first prompt from that machine once it is ready. Needs a token with scope admin.",
		InputSchema: schema(nil, map[string]any{
			"project": prop("string", "A project from list_projects (its name or id) to start the agent in. Give project, folder, or both."),
			"folder":  prop("string", "Absolute path of the folder to work in; with project, one of its folders."),
			"tool":    map[string]any{"type": "string", "enum": []string{"claude", "codex", "shell"}, "description": "claude, codex, or a plain shell (default: the project's, or claude)."},
			"title":   prop("string", "Name on the deck (default: the project's or the folder's name)."),
			"account": prop("string", "claude only: the Claude account to run in, when several are set up (default: the project's, or the default one)."),
			"prompt":  prop("string", "The first task to send once it is ready (optional)."),
			"machine": prop("string", "The machine of the workspace to start it on, its name or tag (default: for a project, the machine the workspace's rules pick among those with a folder of it, and the result's why says why; else this computer. list_agents shows each agent's machine)."),
		})},
	{Name: "list_sessions", Title: "List other sessions",
		Description: "Claude sessions running on this computer that the deck didn't start (in other terminals, or in the background), " +
			"and whether each is on the deck. They can be watched (add_session) but not given prompts. Needs scope admin.",
		InputSchema: schema(nil, map[string]any{"project": prop("string", "Only sessions working in this project's folders: its name (any case) or its id.")}),
		Annotations: map[string]any{"readOnlyHint": true}},
	{Name: "add_session", Title: "Watch a session",
		Description: "Puts a session from list_sessions on the deck, watched: you see its status, but it stays read-only (it runs in its own terminal). Needs scope admin.",
		InputSchema: schema([]string{"session_id"}, map[string]any{"session_id": prop("string", "sessionId from list_sessions.")})},
}

type mcpToolFunc func(s *Server, who devices.Device, a mcpArgs) (string, error)

var mcpToolFuncs map[string]mcpToolFunc

func init() {
	mcpToolFuncs = map[string]mcpToolFunc{
		"list_agents":   toolListAgents,
		"get_agent":     toolGetAgent,
		"send_prompt":   toolSendPrompt,
		"list_queue":    toolListQueue,
		"cancel_queued": toolCancelQueued,
		"answer":        toolAnswer,
		"interrupt":     toolInterrupt,
		"start_agent":   toolStartAgent,
		"list_sessions": toolListSessions,
		"add_session":   toolAddSession,
		// mcp_projects.go
		"list_projects":  toolListProjects,
		"create_project": toolCreateProject,
		"update_project": toolUpdateProject,
		"remove_project": toolRemoveProject,
	}
	mcpTools = append(mcpTools, projectTools...)
}

// agents is the deck's agents as who sees them.
func (s *Server) agents(who devices.Device) ([]model.Agent, error) {
	st, err := mcpAsk[deckstate.DeckStateQuery, model.State](s, who, deckstate.DeckStateQuery{Caller: deviceCaller(who)})
	if err != nil {
		return nil, err
	}
	return asSent(st.Agents), nil
}

// asSent is v as it reads after JSON carried it: text that isn't UTF-8
// reads as U+FFFD. The tools word, measure and cut an agent's text as it
// reads then, as they did when they read the deck from GET /v1/state.
func asSent[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out T
	if json.Unmarshal(b, &out) != nil {
		return v
	}
	return out
}

// acceptsPrompts: the deck can type into the agent's session.
func acceptsPrompts(a model.Agent) bool {
	return a.Status != model.Exited && (!a.External || a.App != "")
}

// runsIn says where an agent runs, from the orchestrator's side.
func runsIn(a model.Agent) string {
	switch {
	case a.App != "":
		return a.App
	case a.External && a.Tool == "claude":
		return "another terminal (read-only)"
	case a.External:
		return "the Codex app (read-only)"
	}
	return "deck"
}

type mcpPrompt struct {
	PromptID string         `json:"promptId"`
	Kind     string         `json:"kind"`
	Title    string         `json:"title"`
	Detail   string         `json:"detail,omitempty"`
	Context  string         `json:"context,omitempty"`
	Options  []model.Option `json:"options"`
}

func promptOf(p *model.Prompt, full bool) *mcpPrompt {
	if p == nil {
		return nil
	}
	m := &mcpPrompt{PromptID: p.ID, Kind: p.Kind, Title: p.Title, Options: p.Options}
	if m.Options == nil {
		m.Options = []model.Option{}
	}
	if full {
		m.Detail, m.Context = p.Detail, p.Context
	} else if len(p.Detail) <= 300 {
		m.Detail = p.Detail
	}
	return m
}

// AgentRow is one agent of list_agents's answer.
type AgentRow struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Folder         string     `json:"folder"`
	Tool           string     `json:"tool"`
	RunsIn         string     `json:"runsIn"`
	Status         string     `json:"status"`
	For            string     `json:"for"`
	Doing          string     `json:"doing,omitempty"`
	LastPrompt     string     `json:"lastPrompt,omitempty"`
	LastAnswer     string     `json:"lastAnswer,omitempty"` // its reply that ended its latest finished turn
	Waiting        *mcpPrompt `json:"waiting,omitempty"`
	Error          string     `json:"error,omitempty"`
	ContextPct     int        `json:"contextPct"`
	Subagents      int        `json:"subagents"`
	Queued         int        `json:"queued"`
	QueueHeld      string     `json:"queueHeld,omitempty"` // its queue holds, and why (a delivered prompt started no turn)
	Unseen         bool       `json:"finishedUnseen,omitempty"`
	AcceptsPrompts bool       `json:"acceptsPrompts"`
	Project        string     `json:"project,omitempty"` // its project's name
	Rank           int        `json:"rank"`
	Links          *linkSides `json:"links,omitempty"` // who it is linked with, by their rank against its own
}

func rowOf(a model.Agent) AgentRow {
	r := AgentRow{ID: a.ID, Title: a.Title, Folder: a.Folder, Tool: a.Tool, RunsIn: runsIn(a), Status: string(a.Status),
		LastPrompt: clip(a.LastPrompt, 160), LastAnswer: clip(a.LastAnswer, 160), Waiting: promptOf(a.Waiting, false), Subagents: len(a.Subagents), Queued: a.Queued,
		Unseen: a.Unseen, AcceptsPrompts: acceptsPrompts(a), Rank: a.Rank}
	if a.AITitle != "" {
		r.Title = a.Title + " (" + a.AITitle + ")"
	}
	if !a.StatusSince.IsZero() {
		r.For = time.Since(a.StatusSince).Round(time.Second).String()
	}
	if a.Activity != nil {
		r.Doing = strings.TrimSpace(a.Activity.Tool + " " + a.Activity.Detail)
	}
	if a.Error != nil {
		r.Error = a.Error.Message
	}
	if a.Project != nil {
		r.Project = a.Project.Name
	}
	if a.Context.Window > 0 {
		r.ContextPct = int(a.Context.Used * 100 / a.Context.Window)
	}
	return r
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xc0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

func asJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", " ")
	return string(b)
}

func toolListAgents(s *Server, who devices.Device, args mcpArgs) (string, error) {
	list, err := s.agents(who)
	if err != nil {
		return "", err
	}
	project := args.str("project")
	on := make(map[string]model.Agent, len(list))
	for _, a := range list {
		on[a.ID] = a
	}
	g, err := s.linkGraph(who, on)
	if err != nil {
		return "", err
	}
	rows := make([]AgentRow, 0, len(list))
	for _, a := range list {
		if !inProject(a, project) {
			continue
		}
		r := rowOf(a)
		r.Links = sidesOf(a.ID, g, on)
		r.QueueHeld = s.QueueHeldWhy(a.ID)
		rows = append(rows, r)
	}
	return asJSON(map[string]any{"agents": rows}), nil
}

// findAgent is agent id as who sees the deck.
func (s *Server) findAgent(who devices.Device, id string) (model.Agent, error) {
	a, err := mcpAsk[agentget.AgentGetQuery, model.Agent](s, who, agentget.AgentGetQuery{AgentID: id, Caller: deviceCaller(who)})
	if errors.Is(err, apperrors.ErrAgentNotFound) {
		return a, fmt.Errorf("no agent %s on the deck: list_agents shows the ids", id)
	}
	return asSent(a), err
}

func toolGetAgent(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	ag, err := s.findAgent(who, id)
	if err != nil {
		return "", err
	}
	type full struct {
		AgentRow
		Cwd       string           `json:"cwd"`
		Branch    string           `json:"branch,omitempty"`
		Model     string           `json:"model,omitempty"`
		Effort    string           `json:"effort,omitempty"`
		Account   string           `json:"account,omitempty"`
		Context   model.Context    `json:"context"`
		Tokens    model.Tokens     `json:"tokens"`
		CostUSD   float64          `json:"costUsd"`
		Turns     int              `json:"turns"`
		Subagents []model.Subagent `json:"subagentList,omitempty"`
		Started   time.Time        `json:"startedAt"`
		Resumable bool             `json:"resumable,omitempty"`
		Note      string           `json:"note,omitempty"`
	}
	f := full{AgentRow: rowOf(ag), Cwd: ag.Cwd, Branch: ag.Branch, Model: ag.Model, Effort: ag.Effort, Context: ag.Context,
		Tokens: ag.Tokens, CostUSD: ag.CostUSD, Turns: ag.Turns, Subagents: ag.Subagents, Started: ag.StartedAt, Resumable: ag.Resumable}
	f.LastPrompt, f.LastAnswer = ag.LastPrompt, ag.LastAnswer
	f.Waiting = promptOf(ag.Waiting, true)
	f.QueueHeld = s.QueueHeldWhy(ag.ID)
	if ag.Account != nil {
		f.Account = ag.Account.Name
	}
	if !f.AcceptsPrompts && ag.Status != model.Exited {
		f.Note = "read-only: it runs in another terminal or app, so the deck can't type into it; start agents with start_agent to give them tasks"
	}
	return asJSON(f), nil
}

func toolSendPrompt(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	text, _ := a["text"].(string)
	mode := prompt.SendMode(a.str("mode"))
	switch {
	case mode == "" && a.flag("interrupt"):
		mode = prompt.Interrupt
	case mode == "" && s.d().Queue == nil:
		mode = prompt.Now // a service without a queue (some tests)
	case mode == "":
		mode = prompt.Queue
	case !mode.Valid():
		return "", errors.New("mode is queue, type, now or interrupt")
	case a.flag("interrupt") && mode != prompt.Interrupt:
		return "", errors.New("interrupt true goes with mode interrupt only (or leave mode out)")
	}
	body := map[string]any{"text": text, "mode": mode}
	front := false
	if mode == prompt.Queue {
		switch pos := a.str("queue_position"); pos {
		case "", "back", "front":
			body["position"] = pos
			front = pos == "front"
		default:
			return "", errors.New("queue_position is back or front")
		}
	}
	c := agentprompt.AgentPromptCommand{AgentID: id, Text: text, Mode: mode, Front: front, Caller: deviceCaller(who)}
	sent, remote, err := s.sendPrompt(who, c, body)
	if err != nil {
		return "", err
	}
	if w := mcpWaits(id, remote); w != "" {
		return w, nil
	}
	queued := mode == prompt.Queue && !sent.Now
	if remote != nil { // another machine's agent: its answer, as that machine gave it
		var r struct {
			Status   string `json:"status"`
			ID       string `json:"id"`
			Position int    `json:"position"`
		}
		_ = json.Unmarshal(remote.body, &r)
		queued, sent.ID, sent.Position = r.Status == "queued", r.ID, r.Position
	}
	if queued {
		res := map[string]any{"status": "queued", "agent_id": id, "queue_id": sent.ID, "position": sent.Position,
			"note": "typed in when " + id + "'s turn ends (status idle); list_queue shows it, cancel_queued takes it back"}
		if sent.CPUHeld {
			m := cpuguard.Machine()
			res["held"] = "the CPU guard: the " + m + " is busy"
			res["note"] = "held by the CPU guard: while the " + m + " is busy, prompts from MCP clients wait in the queue, even for an idle agent. " +
				"Once the " + m + " is calm again, or someone presses Send them now on the deck's Home (or Send now over " + id + "'s queue), it is typed in when " + id + " is idle. " +
				"list_queue shows it, cancel_queued takes it back"
		}
		if why := s.QueueHeldWhy(id); why != "" {
			res["held"] = why
			res["note"] = id + "'s queue holds: " + why + ". Look at it with get_agent; list_queue shows what waits"
		}
		return asJSON(res), nil
	}
	if mode == prompt.Type {
		return "typed: " + id + " has the prompt in its own chat; if it was working, its tool holds it and reads it at its next step (the deck's queue doesn't list it)", nil
	}
	return "sent: " + id + " has the prompt (list_agents shows it running once it starts)", nil
}

// sendPrompt sends c for an MCP tool as POST /v1/agents/{id}/prompt with
// body: the text checked once the caller is, and the route's answer and
// audit line.
func (s *Server) sendPrompt(who devices.Device, c agentprompt.AgentPromptCommand, body any) (queuesvc.Sent, *mcpAnswer, error) {
	route := mcpRoute{method: http.MethodPost, path: "/v1/agents/" + c.AgentID + "/prompt", body: body,
		limit: 3 * prompt.MaxBytes, tooLong: apperrors.PromptBodyHelp}
	return mcpDo(s, who, route, c,
		func(c *agentprompt.AgentPromptCommand) (err error) {
			c.Text, err = cleanPrompt(c.Text)
			return err
		},
		func(sent queuesvc.Sent) (int, string) { return promptAnswer(c, sent) })
}

func toolListQueue(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	var queue []queuedPrompt
	q := queuelist.QueueListQuery{AgentID: id, Caller: deviceCaller(who)}
	if path := "/v1/agents/" + id + "/queue"; s.isRemote(path) {
		out, err := mcpRemoteAsk(s, who, q, path)
		if err != nil {
			return "", err
		}
		var r struct{ Queue []queuedPrompt }
		if err := json.Unmarshal(out, &r); err != nil {
			return "", err
		}
		queue = r.Queue
	} else {
		l, err := mcpAsk[queuelist.QueueListQuery, []queuesvc.Queued](s, who, q)
		if err != nil {
			return "", err
		}
		for _, it := range l {
			queue = append(queue, queuedPrompt{ID: it.ID, Text: it.Text, By: it.By, QueuedAt: it.QueuedAt})
		}
	}
	type row struct {
		QueueID  string    `json:"queue_id"`
		Position int       `json:"position"`
		Text     string    `json:"text"`
		By       string    `json:"by"`
		QueuedAt time.Time `json:"queuedAt"`
	}
	rows := make([]row, 0, len(queue))
	for i, q := range queue {
		rows = append(rows, row{q.ID, i + 1, q.Text, q.By, q.QueuedAt})
	}
	res := map[string]any{"agent_id": id, "queue": rows}
	if why := s.QueueHeldWhy(id); why != "" {
		res["held"] = why
	}
	return asJSON(res), nil
}

func toolCancelQueued(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	qid, err := a.need("queue_id")
	if err != nil {
		return "", err
	}
	route := mcpRoute{method: http.MethodPost, path: "/v1/agents/" + id + "/queue/" + qid + "/cancel"}
	_, remote, err := mcpDo(s, who, route, queuecancel.QueueCancelCommand{AgentID: id, QueueID: qid, Caller: deviceCaller(who)}, nil,
		func(struct{}) (int, string) { return http.StatusNoContent, "cancelled " + qid })
	if err != nil {
		return "", err
	}
	if w := mcpWaits(id, remote); w != "" {
		return w, nil
	}
	return "cancelled " + qid + ": it won't be sent to " + id, nil
}

func toolAnswer(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	pid, err := a.need("prompt_id")
	if err != nil {
		return "", err
	}
	key, err := a.need("key")
	if err != nil {
		return "", err
	}
	route := mcpRoute{method: http.MethodPost, path: "/v1/agents/" + id + "/answer", body: map[string]string{"promptId": pid, "key": key},
		limit: 4096, tooLong: "bad json"}
	c := agentanswer.AgentAnswerCommand{AgentID: id, PromptID: pid, Key: key, Caller: deviceCaller(who)}
	_, remote, err := mcpDo[agentanswer.AgentAnswerCommand, agentsvc.Done](s, who, route, c, nil, nil)
	if err != nil {
		return "", err
	}
	if w := mcpWaits(id, remote); w != "" {
		return w, nil
	}
	return "answered " + id + " with option " + key, nil
}

func toolInterrupt(s *Server, who devices.Device, a mcpArgs) (string, error) {
	id, err := a.need("agent_id")
	if err != nil {
		return "", err
	}
	route := mcpRoute{method: http.MethodPost, path: "/v1/agents/" + id + "/interrupt"}
	c := agentinterrupt.AgentInterruptCommand{AgentID: id, Caller: deviceCaller(who)}
	_, remote, err := mcpDo[agentinterrupt.AgentInterruptCommand, agentsvc.Done](s, who, route, c, nil, nil)
	if err != nil {
		return "", err
	}
	if w := mcpWaits(id, remote); w != "" {
		return w, nil
	}
	return "interrupted " + id + ": its turn is stopped", nil
}

func toolStartAgent(s *Server, who devices.Device, a mcpArgs) (string, error) {
	first, _ := a["prompt"].(string)
	started, err := mcpSend[agentstart.AgentStartCommand, agentsvc.Started](s, who, "start_agent", agentstart.AgentStartCommand{
		Project: a.str("project"), Folder: a.str("folder"), Tool: a.str("tool"), Account: a.str("account"), Title: a.str("title"),
		Prompt: first, Machine: a.str("machine"), Caller: deviceCaller(who)})
	if len(started.Lines()) > 0 && s.d().Devices != nil {
		s.d().Devices.Seen(who.Name)
	}
	if err != nil {
		return "", err
	}
	id, tool := started.ID, started.Tool
	first = started.Prompt
	if started.Machine != "" {
		log.Printf("mcp: %s started agent %s (%s) on %s", who.Name, id, tool, started.Machine)
		res := map[string]any{"agent_id": id, "machine": started.Machine, "started": true, "prompted": started.Prompted}
		if started.Why != "" {
			res["why"] = started.Why
		}
		if started.Prompted {
			res["note"] = started.Machine + " types in the first prompt once the agent is ready, or queues it while the agent asks something first"
		} else {
			res["note"] = "started on " + started.Machine + "; send it a task with send_prompt once list_agents shows it idle"
		}
		return asJSON(res), nil
	}
	st, _ := s.d().Ctl.(controller.Starter)
	log.Printf("mcp: %s started agent %s (%s)", who.Name, id, tool)
	if first == "" {
		res := map[string]any{"agent_id": id, "started": true, "note": "started; send it a task with send_prompt once list_agents shows it idle"}
		if started.Why != "" {
			res["why"] = started.Why
		}
		return asJSON(res), nil
	}
	// As every start (agentsvc.SendFirst): typed in once it is ready, or
	// queued while it asks something first, as POST /v1/agents/{id}/prompt.
	send := func(mode prompt.SendMode, keep bool) (string, error) {
		c := agentprompt.AgentPromptCommand{AgentID: id, Text: first, Mode: mode, Keep: keep, Caller: deviceCaller(who)}
		body := map[string]any{"text": first}
		if mode != prompt.Now {
			body["mode"] = string(mode)
		}
		sent, _, err := s.sendPrompt(who, c, body)
		return sent.ID, err
	}
	// Kept in the queue file while the agent gets ready: a deck restart in
	// that time doesn't lose it.
	q := agentsvc.FirstQueue{
		Keep: func() (string, error) { return send(prompt.Queue, true) },
		TakeBack: func(qid string) (bool, error) {
			route := mcpRoute{method: http.MethodPost, path: "/v1/agents/" + id + "/queue/" + qid + "/cancel"}
			_, _, err := mcpDo(s, who, route, queuecancel.QueueCancelCommand{AgentID: id, QueueID: qid, Caller: deviceCaller(who)}, nil,
				func(struct{}) (int, string) { return http.StatusNoContent, "took back " + qid + " to type it in now" })
			if errors.Is(err, apperrors.ErrNoQueued) {
				return false, nil
			}
			return err == nil, err
		},
	}
	f, err := agentsvc.SendFirst(st, id, func(mode prompt.SendMode) (string, error) { return send(mode, false) }, q)
	if err != nil {
		return "", fmt.Errorf("started %s, but the prompt didn't go through: %v", id, err)
	}
	if f.Prompted {
		res := map[string]any{"agent_id": id, "started": true, "prompted": true}
		if started.Why != "" {
			res["why"] = started.Why
		}
		return asJSON(res), nil
	}
	res := map[string]any{"agent_id": id, "started": true, "prompted": false, "queued": f.Queued, "note": f.Note()}
	if started.Why != "" {
		res["why"] = started.Why
	}
	if f.Asking {
		if ag, err := s.findAgent(who, id); err == nil && ag.Waiting != nil {
			res["waiting"] = promptOf(ag.Waiting, true)
		}
	}
	return asJSON(res), nil
}

func toolListSessions(s *Server, who devices.Device, args mcpArgs) (string, error) {
	l, err := mcpAsk[sessionlist.SessionListQuery, any](s, who, sessionlist.SessionListQuery{Caller: deviceCaller(who)})
	if err != nil {
		return "", err
	}
	// The list as GET /v1/live gives it, read back: each session's keys in
	// the order the tool has always given them.
	out, _ := json.Marshal(map[string]any{"sessions": l})
	project := args.str("project")
	if project == "" {
		var v any
		_ = json.Unmarshal(out, &v)
		return asJSON(v), nil
	}
	var v struct {
		Sessions []map[string]any `json:"sessions"`
	}
	_ = json.Unmarshal(out, &v)
	rows := make([]map[string]any, 0, len(v.Sessions))
	for _, row := range v.Sessions {
		cwd, _ := row["cwd"].(string)
		if p := s.projectOf(cwd); p != nil && (p.ID == project || strings.EqualFold(p.Name, project)) {
			rows = append(rows, row)
		}
	}
	return asJSON(map[string]any{"sessions": rows}), nil
}

// projectOf is the project a working folder is in (nil: none, or no projects).
func (s *Server) projectOf(cwd string) *model.Project {
	if s.d().Store == nil || cwd == "" {
		return nil
	}
	projects := s.DeckModel().Projects
	if projects == nil {
		return nil
	}
	p, _ := projects.ProjectOf(cwd)
	return p
}

func toolAddSession(s *Server, who devices.Device, a mcpArgs) (string, error) {
	sid, err := a.need("session_id")
	if err != nil {
		return "", err
	}
	route := mcpRoute{method: http.MethodPost, path: "/v1/live/" + sid + "/add"}
	c := sessionadd.SessionAddCommand{SessionID: sid, Slot: -1, Caller: deviceCaller(who)} // the first free slot
	if _, _, err := mcpDo[sessionadd.SessionAddCommand, agentsvc.Done](s, who, route, c, nil, nil); err != nil {
		return "", err
	}
	return "session " + sid + " is on the deck, watched (read-only)", nil
}

// Tools are the tools tools/list gives, in its order.
func Tools() []Tool { return mcpTools }

// CallTool runs the tool named name for who with args, as tools/call runs
// it, and gives its text or its error.
func (s *Server) CallTool(who devices.Device, name string, args map[string]any) (string, error) {
	tool, ok := mcpToolFuncs[name]
	if !ok {
		return "", errors.New("no tool named " + name + " (see tools/list)")
	}
	return tool(s, who, mcpArgs(args))
}
