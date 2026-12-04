package link

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/link/linkpb"
)

// The simulated board says what a real one draws for machines: nothing on a
// deck of one, else the letter and colour, and away while out of reach.
func TestDescribeMachine(t *testing.T) {
	line := func(a *linkpb.Agent) string {
		return Describe(&linkpb.Frame{Body: &linkpb.Frame_AgentChanged{AgentChanged: &linkpb.AgentChanged{Agent: a}}})
	}
	if l := line(&linkpb.Agent{Id: "k3f9a2", Title: "web-shop", Reachable: true}); strings.Contains(l, " on ") {
		t.Errorf("a deck of one: %q", l)
	}
	if l := line(&linkpb.Agent{Id: "k3f9a2@h", Title: "demo-api", Machine: "home-1", MachineTag: "h", Reachable: true}); !strings.HasSuffix(l, " · on home-1 (H, colour 0)") {
		t.Errorf("online: %q", l)
	}
	if l := line(&linkpb.Agent{Id: "k3f9a2@h", Machine: "home-1", MachineColor: 3}); !strings.HasSuffix(l, " · on home-1 (H, colour 3) · away") {
		t.Errorf("away: %q", l)
	}
}
