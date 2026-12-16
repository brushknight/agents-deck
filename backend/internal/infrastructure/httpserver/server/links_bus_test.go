package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/linkset"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	linksvc "github.com/brushknight/agents-deck/backend/internal/application/services/link"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// A rank or project change for another machine's agent runs the edit rule
// here before it goes there; what passes goes on (here: to no machine).
func TestRemoteEditRunsTheRuleHere(t *testing.T) {
	s := linksDeck(t)
	s.Node = &node.Manager{Name: "studio", Path: filepath.Join(t.TempDir(), "machines.json")}
	s.DeckModel().Remote = readdeck.RemoteFunc(func() []model.Agent {
		return []model.Agent{{ID: "far1@attic", Rank: 70}, {ID: "low9@attic", Rank: 10}}
	})
	const sent = "no machine of this workspace has the tag in "
	for _, c := range []struct {
		who, path, body string
		code            int
		says            string
	}{
		{"mcp:main/mid", "/v1/agents/far1@attic/rank", `{"rank": 5}`, 403, "not below mid"},
		{"mcp:main/mid", "/v1/agents/low9@attic/rank", `{"rank": 5}`, 404, sent},
		{"mcp:main/mid", "/v1/agents/low9@attic/rank", `{"rank": 500}`, 400, "a rank is 0 to 100"},
		{"mcp:main/mid", "/v1/agents/low9@attic/rank", `{}`, 400, `body must be`},
		{"mcp:main/mid", "/v1/agents/far1@attic/project", `{"project": ""}`, 403, "not below mid"},
		{"mcp:main/mid", "/v1/agents/low9@attic/project", `{"project": ""}`, 404, sent},
		{"mcp:main/mid", "/v1/agents/ghost@attic/project", `{"project": ""}`, 404, "no agent ghost@attic"},
		{"mcp:main", "/v1/agents/low9@attic/rank", `{}`, 400, `body must be`},
		{"mcp:main", "/v1/agents/low9@attic/rank", `{"rank": 5}`, 403, "can't tell which agent"},
		{"local", "/v1/agents/far1@attic/rank", `{}`, 404, sent}, // anything goes on to the other machine
		{"boss", "/v1/agents/far1@attic/project", `{"project": ""}`, 404, sent},
	} {
		if code, out := as(s, c.who, "PUT", c.path, c.body); code != c.code || !strings.Contains(out, c.says) {
			t.Errorf("%s PUT %s %s: %d %s, want %d %q", c.who, c.path, c.body, code, out, c.code, c.says)
		}
	}
}

// A link change has one audit line, through the API and on the bus.
func TestLinkCommandsAuditedOnce(t *testing.T) {
	s := linksDeck(t)
	if code, out := as(s, "boss", "PUT", "/v1/links/low1/low2", ""); code != 204 {
		t.Fatalf("%d %s", code, out)
	}
	by := deviceCaller(devices.Device{Name: "boss", Scope: access.Admin})
	if _, err := bus.Send[linkset.LinkSetCommand, linksvc.Done](context.Background(), s.Commands(),
		linkset.LinkSetCommand{A: "low1", B: "peer", Caller: by}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(s.Audit.Path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{`"action":"PUT /v1/links/low1/low2","status":204`, `"action":"PUT /v1/links/low1/peer","status":204`}
	if len(lines) != len(want) {
		t.Fatalf("%d lines: %s", len(lines), b)
	}
	for i, l := range lines {
		if !strings.Contains(l, `"device":"boss",`+want[i]) {
			t.Errorf("audit line %s", l)
		}
	}
}

// get_hierarchy asks the bus: with no handler there is no tree.
func TestHierarchyAsksTheBus(t *testing.T) {
	s := linksDeck(t)
	s.Links.Link("mid", "low1")
	viewer := devices.Device{Name: "mcp:looker/mid", Scope: access.View}
	if out, err := toolGetHierarchy(s, viewer, mcpArgs{}); err != nil || !strings.HasPrefix(out, "mid ") {
		t.Errorf("a view token: %q %v", out, err)
	}
	if _, err := toolGetHierarchy(s, devices.Device{Name: "mcp:none/mid"}, mcpArgs{}); err == nil || !strings.Contains(err.Error(), "wider scope") {
		t.Errorf("no scope: %v", err)
	}
	s.bus = bus.New(nil, nil, nil)
	if _, err := toolGetHierarchy(s, viewer, mcpArgs{}); err == nil || !strings.Contains(err.Error(), "no handler") {
		t.Errorf("without the bus: %v", err)
	}
}

// get_hierarchy sees the deck as the caller does: a magic trick's giver
// doesn't see the agents taken from its screen.
func TestHierarchySeesWhatTheCallerSees(t *testing.T) {
	s := linksDeck(t)
	s.Links.Link("mid", "low1")
	giver, err := s.Devices.Board("aa:01", "wall-panel", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	receiver, _ := s.Devices.Board("aa:02", "small-board", "1.0.0")
	s.Devices.SetMotion(receiver.Name, true) // a knock takes the agents
	if err := s.Devices.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}
	s.setStash(receiver.Name, []string{"low1"})
	if out, err := toolGetHierarchy(s, giver, mcpArgs{"agent_id": "mid"}); err != nil || strings.Contains(out, "low1") {
		t.Errorf("the giver: %q %v", out, err)
	}
	if out, err := toolGetHierarchy(s, mcpAs("mcp:main/mid"), mcpArgs{}); err != nil || !strings.Contains(out, "  low1 ") {
		t.Errorf("anyone else: %q %v", out, err)
	}
}

// A refused get_hierarchy is audited as it was when the tool read the deck
// through the API: the first route it reads, and the scope it lacks. A
// token's stored scope can be one no listener knows (a hand-edited file).
func TestHierarchyRefusalIsAudited(t *testing.T) {
	s := linksDeck(t)
	odd := devices.Device{Name: "mcp:odd", Scope: access.Scope("bogus")}
	if _, err := toolGetHierarchy(s, odd, mcpArgs{}); err == nil || !strings.Contains(err.Error(), "wider scope") {
		t.Fatalf("a bogus scope: %v", err)
	}
	b, _ := os.ReadFile(s.Audit.Path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := `"device":"mcp:odd","action":"GET /v1/state","status":403,"detail":"refused: bogus, needs view"}`
	if len(lines) != 1 || !strings.HasSuffix(lines[0], want) {
		t.Errorf("audit: %s", b)
	}
	// One that goes through writes no line.
	if _, err := toolGetHierarchy(s, mcpAs("mcp:main/mid"), mcpArgs{}); err != nil {
		t.Fatal(err)
	}
	if b2, _ := os.ReadFile(s.Audit.Path); string(b2) != string(b) {
		t.Errorf("a read was audited: %s", b2)
	}
}

// The edit rule reads the whole deck, other machines' agents and their ranks
// too, from the deck's read model: a link to another machine's agent is
// made, and another machine's agent may change what is below it here.
func TestEditRuleSeesOtherMachinesAgents(t *testing.T) {
	s := linksDeck(t)
	s.DeckModel().Remote = readdeck.RemoteFunc(func() []model.Agent {
		return []model.Agent{{ID: "far1@attic", Rank: 70}}
	})
	if code, out := as(s, "local", "PUT", "/v1/links/low1/far1@attic", ""); code != 204 {
		t.Errorf("a link to another machine's agent: %d %s", code, out)
	}
	if code, out := as(s, "mcp:main/far1@attic", "PUT", "/v1/agents/low2/rank", `{"rank": 20}`); code != 204 {
		t.Errorf("another machine's agent ranks one below it here: %d %s", code, out)
	}
	if r, _ := s.Store.Rank("low2"); r != 20 {
		t.Errorf("low2's rank: %d", r)
	}
}
