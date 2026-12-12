// Package pethatch is the command that hatches an agent's pet egg that is ready.
package pethatch

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// PetHatchCommand hatches an agent's pet egg that is ready.
type PetHatchCommand struct {
	AgentID string
	Caller  access.Caller // set by the transport
}

func (PetHatchCommand) Name() string            { return "POST /v1/agents/{id}/pet/hatch" }
func (PetHatchCommand) Need() access.Scope      { return access.Act }
func (PetHatchCommand) Surface() access.Surface { return access.Network }
func (c PetHatchCommand) By() access.Caller     { return c.Caller }
func (c PetHatchCommand) Agent() string         { return c.AgentID }

// Unlocked: it changes the deck, not what the agent does, so it never
// waits for a prompt or a restart to finish.
func (PetHatchCommand) Unlocked() {}
