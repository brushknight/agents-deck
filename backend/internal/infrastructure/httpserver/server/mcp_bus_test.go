package server

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// toolDeck is an MCP test server whose controller starts and restarts
// agents (fakes: nothing real starts), with a project list and traffic.
func toolDeck(t *testing.T) (*Server, *restartCtl, *fakeBook, map[string]string) {
	t.Helper()
	s, ctl, tok := newMCPServer(t)
	rc := &restartCtl{mcpCtl: ctl}
	s.Ctl = rc
	book := &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Folders: []string{"/work/harbor"}}}}
	s.Projects = book
	s.Traffic = traffic.New(time.Now)
	return s, rc, book, tok
}

// Each command only MCP sends needs admin, works from the network side, and
// is the one way its tool acts: with a bus that has no handlers, the tool
// fails.
func TestToolCommands(t *testing.T) {
	s, _, _, _ := toolDeck(t)
	n := 0
	for _, m := range s.Commands().Messages() {
		if _, ok := toolCommands[m.Name()]; !ok {
			continue
		}
		n++
		if m.Need() != access.Admin || m.Surface() != access.Network {
			t.Errorf("%s needs %s on %v", m.Name(), m.Need(), m.Surface())
		}
		if _, free := m.(bus.Aimed); free {
			if _, unlocked := m.(bus.Unlocked); !unlocked {
				t.Errorf("%s waits for the agent's lock", m.Name())
			}
		}
	}
	if n != len(toolCommands) {
		t.Errorf("%d of %d tool commands on the bus", n, len(toolCommands))
	}
	bare, rc, book, _ := toolDeck(t)
	bare.busOnce.Do(func() { bare.bus = bus.New(nil, nil, nil) })
	chief := devices.Device{Name: "mcp:chief", Scope: access.Admin, As: access.Token("chief", "")}
	for name, c := range toolCommands {
		if _, err := mcpToolFuncs[c.tool](bare, chief, c.args); err == nil || !errors.Is(err, bus.ErrNoHandler) {
			t.Errorf("%s doesn't go through the bus: %v", name, err)
		}
	}
	if len(rc.asked) != 0 || len(rc.started) != 0 || len(book.created)+len(book.removed)+len(book.changed) != 0 {
		t.Errorf("reached past the bus: %v %v %+v", rc.asked, rc.started, book)
	}
}

// A refused tool writes exactly one line, under the whole caller, with the
// words it always had, and its answer says what to make instead. Nothing
// reaches the controller or the project list.
func TestToolRefusalsWriteOneLine(t *testing.T) {
	for _, who := range []string{"looker", "doer"} {
		s, rc, book, tok := toolDeck(t)
		h := s.LocalHandler()
		scope := map[string]string{"looker": "view", "doer": "act"}[who]
		for _, c := range toolCommands {
			_, out := rpc(h, "/mcp", tok[who], call(c.tool, c.args))
			want := "mcp:" + who + " may " + scope + ", " + c.tool + " needs admin: create a token with scope admin in Settings, MCP"
			if text, isErr := toolText(t, out); !isErr || text != want {
				t.Errorf("%s as %s: %q", c.tool, who, text)
			}
		}
		lines := auditLines(t, s)
		if len(lines) != len(toolCommands) {
			t.Fatalf("%s: %d lines for %d refusals: %+v", who, len(lines), len(toolCommands), lines)
		}
		seen := map[string]bool{}
		for _, e := range lines {
			if e.Device != "mcp:"+who || e.Status != 403 || e.Detail != "refused: "+scope+", needs admin" {
				t.Errorf("%s: %+v", who, e)
			}
			seen[e.Action] = true
		}
		for name := range toolCommands {
			if !seen[name] {
				t.Errorf("%s: no line for %s", who, name)
			}
		}
		if len(rc.asked) != 0 || len(rc.started) != 0 || len(book.created)+len(book.removed)+len(book.changed)+len(book.started) != 0 {
			t.Errorf("%s reached past the bus: %v %v %+v", who, rc.asked, rc.started, book)
		}
		if p := s.Traffic.Pairs(); len(p) != 0 {
			t.Errorf("%s: traffic for a refusal: %+v", who, p)
		}
	}
}

// An admin call writes the lines it always wrote: one per act, worded as
// before, none for a call stopped at a wrong argument; traffic only for an
// agent started or a restart under way that was asked for by id.
func TestToolCallsWriteTheirLines(t *testing.T) {
	type line struct {
		Action string
		Status int
		Detail string
	}
	for _, c := range []struct {
		tool    string
		args    mcpArgs
		errText string // "" for none
		lines   []line
		traffic []string
	}{
		{"start_agent", mcpArgs{"folder": "/work/new"}, "", []line{{"start agent", 200, "claude n1"}}, []string{"n1"}},
		{"start_agent", mcpArgs{"project": "harbor"}, "", []line{{"start agent", 200, "codex new1"}}, []string{"new1"}},
		{"start_agent", mcpArgs{"project": "nowhere"}, "no project called nowhere", []line{{"start agent", 400, " "}}, nil},
		{"start_agent", mcpArgs{}, "give project (from list_projects) or folder", nil, nil},
		{"start_agent", mcpArgs{"folder": "/work/new", "tool": "vim"}, "tool must be claude, codex or shell", nil, nil},
		{"start_agent", mcpArgs{"folder": "/work/new", "prompt": "a\x00b"}, "the prompt has control characters: only text, newlines and tabs can be typed", nil, nil},
		{"restart_agent", mcpArgs{"agent_id": "a1"}, "", []line{{"restart agent a1", 202, "restarting"}}, []string{"a1"}},
		{"restart_agent", mcpArgs{"agent_id": "busy"}, "", []line{{"restart agent busy", 409, "skipped: busy: working"}}, nil},
		{"restart_agent", mcpArgs{}, "agent_id is required (list_agents shows them)", nil, nil},
		{"restart_idle_agents", mcpArgs{}, "", []line{{"restart agent a1", 202, "restarting"}, {"restart agent busy", 409, "skipped: busy: working"}}, nil},
		{"restart_idle_agents", mcpArgs{"dry_run": true}, "", nil, nil},
		{"create_project", mcpArgs{"name": "garden", "folders": []any{"/work/garden"}}, "", []line{{"create project", 200, "garden"}}, nil},
		{"create_project", mcpArgs{"name": "garden"}, "give the project's folder", []line{{"create project", 400, "garden"}}, nil},
		{"create_project", mcpArgs{"folders": []any{"/work/garden"}}, "name is required", nil, nil},
		{"update_project", mcpArgs{"project": "harbor", "name": "port"}, "", []line{{"change project", 200, "harbor"}}, nil},
		{"update_project", mcpArgs{"project": "harbor", "name": " "}, "name can't be empty: leave it out to keep the name", nil, nil},
		{"update_project", mcpArgs{"name": "port"}, "project is required", nil, nil},
		{"remove_project", mcpArgs{"project": "harbor"}, "", []line{{"remove project", 200, "harbor"}}, nil},
		{"remove_project", mcpArgs{}, "project is required", nil, nil},
	} {
		s, _, _, _ := toolDeck(t)
		// An agent-bound token: the lines name the agent, and traffic comes from it.
		who := devices.Device{Name: "mcp:chief/k3f9a2", Scope: access.Admin, As: access.Token("chief", "k3f9a2")}
		_, err := mcpToolFuncs[c.tool](s, who, c.args)
		switch {
		case c.errText == "" && err != nil, c.errText != "" && err == nil:
			t.Errorf("%s %v: %v", c.tool, c.args, err)
		case c.errText != "" && err.Error() != c.errText:
			t.Errorf("%s %v: %q, want %q", c.tool, c.args, err, c.errText)
		}
		var got []line
		for _, e := range auditLines(t, s) {
			if e.Device != "mcp:chief/k3f9a2" {
				t.Errorf("%s: line by %q", c.tool, e.Device)
			}
			got = append(got, line{e.Action, e.Status, e.Detail})
		}
		if !reflect.DeepEqual(got, c.lines) {
			t.Errorf("%s %v: lines %+v, want %+v", c.tool, c.args, got, c.lines)
		}
		var to []string
		for _, p := range s.Traffic.Pairs() {
			if p.From != "k3f9a2" || p.Count1h != 1 {
				t.Errorf("%s: traffic %+v", c.tool, p)
			}
			to = append(to, p.To)
		}
		if !reflect.DeepEqual(to, c.traffic) {
			t.Errorf("%s %v: traffic to %v, want %v", c.tool, c.args, to, c.traffic)
		}
	}
}

// restart_agent answers the controller's result as it is.
func TestRestartAnswersTheResult(t *testing.T) {
	s, _, _, _ := toolDeck(t)
	who := devices.Device{Name: "mcp:chief", Scope: access.Admin, As: access.Token("chief", "")}
	text, err := toolRestartAgent(s, who, mcpArgs{"agent_id": "busy", "force": true})
	if err != nil {
		t.Fatal(err)
	}
	var got model.RestartResult
	if json.Unmarshal([]byte(text), &got) != nil || got.Result != model.RestartStarted || got.ID != "busy" || !strings.Contains(text, `"title":"busy"`) {
		t.Errorf("%s", text)
	}
}

// A project call stopped before the project list (no name) leaves the
// caller unmarked; one that reached the list marks it seen, as before.
func TestProjectCallMarksSeenOnlyOnceItActed(t *testing.T) {
	s, _, _, _ := toolDeck(t)
	boss, _ := s.Devices.Get("boss")
	if _, err := toolCreateProject(s, boss, mcpArgs{"folders": []any{"/work/garden"}}); err == nil {
		t.Fatal("created a project with no name")
	}
	if d, _ := s.Devices.Get("boss"); !d.LastSeen.IsZero() || len(auditLines(t, s)) != 0 {
		t.Errorf("marked seen (%v) or audited for a call that stopped first", d.LastSeen)
	}
	if _, err := toolCreateProject(s, boss, mcpArgs{"name": "garden", "folders": []any{"/work/garden"}}); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Devices.Get("boss"); d.LastSeen.IsZero() {
		t.Error("a project change didn't mark the caller seen")
	}
}
