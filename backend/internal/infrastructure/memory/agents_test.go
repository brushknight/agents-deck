package memory

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository/repositorytest"
)

func TestAgentsContract(t *testing.T) {
	repositorytest.RunAgents(t, func(*testing.T) repository.AgentRepository { return &Agents{} })
}
