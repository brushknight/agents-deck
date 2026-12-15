// Package agentstart is the command that starts a new agent in a folder or a project.
package agentstart

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentStartCommand starts a new agent: in Folder, or in one of Project's
// folders (Folder then picks which). It has no route: the MCP tool
// start_agent sends it, so its name is the tool's audit action.
type AgentStartCommand struct {
	Project string // a project's name or id; "" for none
	Folder  string
	Tool    string // claude, codex or shell; "" for the project's, or claude
	Account string // the Claude account; "" for the project's, or the default
	Title   string
	// Prompt is the first prompt the transport types in once the agent is
	// ready. The start checks it, so a prompt that can't be sent never
	// starts an agent; "" or blanks for none.
	Prompt string
	Caller access.Caller // set by the transport
}

func (AgentStartCommand) Name() string            { return "mcp start_agent" }
func (AgentStartCommand) Need() access.Scope      { return access.Admin }
func (AgentStartCommand) Surface() access.Surface { return access.Network }
func (c AgentStartCommand) By() access.Caller     { return c.Caller }
