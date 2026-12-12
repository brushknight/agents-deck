// Package repository holds the ports the deck keeps its state through,
// between runs.
package repository

import "github.com/brushknight/agents-deck/backend/internal/domain/agent"

// AgentRepository keeps the deck's own agents between runs (agents.json).
// Agents mirrored from other apps are never given to it.
//
// The adapters are filestore.AgentFile and memory.Agents; the suite in
// repositorytest checks both against the same contract.
type AgentRepository interface {
	// Load is every agent kept: none, and no error, on the first run.
	Load() ([]agent.Record, error)
	// Save replaces what is kept with records.
	Save(records []agent.Record) error
}
