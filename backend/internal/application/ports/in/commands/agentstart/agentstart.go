// Package agentstart is the command that starts a new agent in a folder or a project.
package agentstart

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentStartCommand starts a new agent: in Folder, or in one of Project's
// folders (Folder then picks which), on this machine or on another machine
// of the workspace (Machine). POST /v1/agents, the MCP tool start_agent
// and Deck Link's StartAgent send it.
type AgentStartCommand struct {
	Project string // a project's name or id; "" for none
	Folder  string
	Tool    string // claude, codex or shell; "" for the project's, or claude
	Account string // the Claude account; "" for the project's, or the default
	Title   string
	// Prompt is the first prompt the agent gets once it is ready. The start
	// checks it, so a prompt that can't be sent never starts an agent; ""
	// or blanks for none.
	Prompt string
	// Machine is the machine of the workspace to start it on: its name or
	// its tag. "" (or this machine's name): here, unless the project has
	// no folder here and another machine has one.
	Machine string
	// SendFirst: the start sends the first prompt itself, after it
	// answered, once the agent is ready (the API, Deck Link). Without it
	// the transport sends it (MCP waits to say what became of it). A start
	// on another machine always leaves the prompt to that machine.
	SendFirst bool
	Caller    access.Caller // set by the transport
}

func (AgentStartCommand) Name() string            { return "POST /v1/agents" }
func (AgentStartCommand) Need() access.Scope      { return access.Admin }
func (AgentStartCommand) Surface() access.Surface { return access.Network }
func (c AgentStartCommand) By() access.Caller     { return c.Caller }
