// Package agentproject is the command that puts an agent in a project.
package agentproject

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// AgentProjectCommand puts agent AgentID in Project, a project's id or
// name; "" is no project, and nil goes back to the project of its folder.
type AgentProjectCommand struct {
	AgentID string
	Project *string
	Caller  access.Caller // set by the transport
}

func (AgentProjectCommand) Name() string            { return "PUT /v1/agents/{id}/project" }
func (AgentProjectCommand) Need() access.Scope      { return access.Admin }
func (AgentProjectCommand) Surface() access.Surface { return access.Network }
func (c AgentProjectCommand) By() access.Caller     { return c.Caller }
func (c AgentProjectCommand) Agent() string         { return c.AgentID }

// Unlocked: a project changes how the deck groups the agent, not what the
// agent does or types.
func (AgentProjectCommand) Unlocked() {}
