package daemon

import (
	"slices"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
)

// Every agent the deck starts, restarts or resumes gets its id in
// AGENTSDECK_AGENT_ID, for agentctl mcp to label its calls with.
func TestAgentEnvHasID(t *testing.T) {
	env := agentEnv("k3f9a2")
	if !slices.Contains(env, controller.AgentIDEnv+"=k3f9a2") || !slices.Contains(env, "AGENTSTERM_ID=k3f9a2") {
		t.Errorf("env: %v", env)
	}
}
