package store

import "github.com/brushknight/agents-deck/backend/internal/domain/agent"

// The question form moved to the domain (agent.Form); these names keep
// every caller as it was.
type (
	Form         = agent.Form
	FormQuestion = agent.FormQuestion
	FormOption   = agent.FormOption
)
