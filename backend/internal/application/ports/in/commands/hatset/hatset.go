// Package hatset is the command that sets the hat the agents in a folder wear.
package hatset

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// HatSetCommand sets the hat the agents in a folder wear.
type HatSetCommand struct {
	Folder string // the folder whose agents wear it
	Shape  string
	Color  string
	Auto   bool          // back to the hat the deck picks
	Caller access.Caller // set by the transport
}

func (HatSetCommand) Name() string            { return "POST /v1/hats" }
func (HatSetCommand) Need() access.Scope      { return access.Act }
func (HatSetCommand) Surface() access.Surface { return access.Network }
func (c HatSetCommand) By() access.Caller     { return c.Caller }

// AgentHatSetCommand sets the hat for the folder an agent works in.
type AgentHatSetCommand struct {
	AgentID      string
	Shape, Color string
	Auto         bool
	Caller       access.Caller // set by the transport
}

func (AgentHatSetCommand) Name() string            { return "POST /v1/agents/{id}/hat" }
func (AgentHatSetCommand) Need() access.Scope      { return access.Act }
func (AgentHatSetCommand) Surface() access.Surface { return access.Network }
func (c AgentHatSetCommand) By() access.Caller     { return c.Caller }
func (c AgentHatSetCommand) Agent() string         { return c.AgentID }

// Unlocked: a hat changes the deck, not what the agent does.
func (AgentHatSetCommand) Unlocked() {}
