package controller

import "testing"

// Agents already running keep this name in their environment: renaming it
// would drop their label on every MCP call.
func TestAgentIDEnv(t *testing.T) {
	if AgentIDEnv != "AGENTSDECK_AGENT_ID" {
		t.Errorf("AgentIDEnv %q", AgentIDEnv)
	}
}
