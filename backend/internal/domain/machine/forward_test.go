package machine

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func TestAgentCall(t *testing.T) {
	for _, rest := range []string{"answer", "prompt", "queue", "focus", "interrupt", "dismiss", "move", "attention",
		"hat", "resume", "pet/hatch", "handoff", "rank", "project", "queue/qza1ynl/cancel", "queue/q-1_x.y/cancel"} {
		if !AgentCall(rest) {
			t.Errorf("%q refused", rest)
		}
	}
	for _, rest := range []string{"", "/", "nothing", "rank?", "rank/", "%72ank", "Rank", "queue/", "queue//cancel",
		"queue/../cancel", "queue/./cancel", "queue/.hidden/cancel", "queue/a/b/cancel", "queue/q1?/cancel",
		"queue/q1#/cancel", "queue/q1%2F/cancel", "pet", "pet/hatch/x", "../dismiss", "./interrupt", "dismiss?",
		"interrupt#", "prompt\n", "queue/" + strings.Repeat("q", 129) + "/cancel"} {
		if AgentCall(rest) {
			t.Errorf("%q taken", rest)
		}
	}
}

func TestPattern(t *testing.T) {
	for rest, want := range map[string]string{"prompt": "prompt", "pet/hatch": "pet/hatch", "queue": "queue",
		"queue/qza1ynl/cancel": "queue/{qid}/cancel"} {
		if got := Pattern(rest); got != want {
			t.Errorf("%q: %q, want %q", rest, got, want)
		}
	}
}

func TestQueueID(t *testing.T) {
	for rest, want := range map[string]string{"queue/qza1ynl/cancel": "qza1ynl", "queue/q-1_x.y/cancel": "q-1_x.y",
		"queue": "", "prompt": "", "pet/hatch": "", "": ""} {
		if got := QueueID(rest); got != want {
			t.Errorf("%q: %q, want %q", rest, got, want)
		}
	}
}

// A machine takes only a call for one of its own agents, as the sender
// writes it after the forward rule: no tag, nothing odd, nothing after it.
func TestReceived(t *testing.T) {
	for path, want := range map[string][2]string{
		"/v1/agents/k3f9a2/prompt":               {"k3f9a2", "prompt"},
		"/v1/agents/k3f9a2/pet/hatch":            {"k3f9a2", "pet/hatch"},
		"/v1/agents/k3f9a2/queue/qza1ynl/cancel": {"k3f9a2", "queue/qza1ynl/cancel"},
	} {
		id, rest, ok := Received(path)
		if !ok || id != want[0] || rest != want[1] {
			t.Errorf("%s: %q %q %v", path, id, rest, ok)
		}
	}
	for _, path := range []string{
		"", "/v1/agents/", "/v1/agents/k3f9a2", "/v1/agents/k3f9a2/", "/v1/agents//prompt",
		"/v1/agents/k3f9a2@a/prompt", // a tag: another machine's agent, never forwarded on
		"/v1/agents/k3f9a2/dismiss?", // a query
		"/v1/agents/k3f9a2/dismiss?/interrupt",
		"/v1/agents/k3f9a2?/interrupt",
		"/v1/agents/k3f9a2/interrupt?x=1",
		"/v1/agents/k3f9a2/interrupt#",
		"/v1/agents/k3f9a2/%72ank",
		"/v1/agents/k3f9a2%2Fdismiss/interrupt",
		"/v1/agents/k3f9a2/../k3f9a2/dismiss",
		"/v1/agents/k3f9a2/./interrupt",
		"/v1/agents/k3f9a2//interrupt",
		"/v1/agents/K3F9A2/interrupt",
		"/v1/agents/k3f9a2 /interrupt",
		"/v1/agents/k3f9a2\n/interrupt",
		"/v1/agents/" + strings.Repeat("k", 41) + "/interrupt",
		"/v1/agents/k3f9a2/queue/../../dismiss/cancel",
		"/v1/links/k3f9a2/b2",
		"/v1/restore",
		"/v2/agents/k3f9a2/prompt",
		"v1/agents/k3f9a2/prompt",
	} {
		if id, rest, ok := Received(path); ok {
			t.Errorf("%q taken as %q %q", path, id, rest)
		}
	}
}

// What a call from another machine holds here: its caller's scope there,
// never more than the machine's own; act from a machine that names none.
func TestScope(t *testing.T) {
	for _, c := range []struct {
		asked   string
		machine access.Scope
		want    access.Scope
		ok      bool
	}{
		{"view", access.Admin, access.View, true},
		{"act", access.Admin, access.Act, true},
		{"admin", access.Admin, access.Admin, true},
		{"", access.Admin, access.Act, true}, // a machine from before 0.8.0
		{"admin", access.Act, access.Act, true},
		{"admin", access.View, access.View, true},
		{"act", access.View, access.View, true},
		{"", access.View, access.View, true},
		{"admin", "", "", true}, // a machine with no scope here can do nothing
		{"root", access.Admin, "", false},
		{"Admin", access.Admin, "", false},
		{" admin", access.Admin, "", false},
	} {
		got, ok := Scope(c.asked, c.machine)
		if got != c.want || ok != c.ok {
			t.Errorf("Scope(%q, %q) = %q %v, want %q %v", c.asked, c.machine, got, ok, c.want, c.ok)
		}
	}
}
