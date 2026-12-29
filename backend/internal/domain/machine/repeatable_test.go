package machine

import "testing"

// Only a read of a handover's archive, for an agent of this machine, runs
// without its key kept.
func TestRepeatable(t *testing.T) {
	for path, want := range map[string]bool{
		"/v1/agents/k3f9a2/handover/read":   true,
		"/v1/agents/k3f9a2/handover/export": false,
		"/v1/agents/k3f9a2/handover/done":   false,
		"/v1/agents/k3f9a2/prompt":          false,
		"/v1/agents/k3f9a2@a/handover/read": false,
		"/v1/agents/../handover/read":       false,
		"/node/v1/handover/read":            false,
	} {
		if Repeatable(path) != want {
			t.Errorf("%s: %v", path, !want)
		}
	}
}
