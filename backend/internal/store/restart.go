package store

import "github.com/brushknight/agents-deck/backend/internal/domain/agent"

// Restartable is what the restart rule (agent.CanRestart) reads of an entry.
func (e *Entry) Restartable() agent.Restartable {
	return agent.Restartable{
		Status:    e.A.Status,
		Tool:      e.A.Tool,
		External:  e.External || e.A.External,
		Lost:      e.A.Lost,
		Sim:       e.Sim,
		SessionID: e.SessionID,
	}
}
