package server

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentfocus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// auditLines is the audit log, one entry per line.
func auditLines(t *testing.T, s *Server) []devices.AuditEntry {
	t.Helper()
	b, _ := os.ReadFile(s.Audit.Path)
	var out []devices.AuditEntry
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var e devices.AuditEntry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("audit line %q: %v", l, err)
		}
		out = append(out, e)
	}
	return out
}

// A request beyond the caller's scope writes one audit line, with the
// caller, the request, 403 and what it lacks: on the network listener, from
// a Deck Link board and from an MCP token alike, for a listed route, a read
// and a change no route is listed for.
func TestRefusalsAreAudited(t *testing.T) {
	token := devices.Device{Name: "mcp:looker", Scope: devices.View, As: access.Token("looker", "")}
	for _, c := range []struct {
		name, method, path string
		run                func(s *Server) int
		who, detail        string
	}{
		{"network, view focus", "POST", "/v1/agents/a1/focus", func(s *Server) int {
			return do(s.DeviceHandler(), "POST", "/v1/agents/a1/focus", "", map[string]string{"Device": "viewer"}).Code
		}, "viewer", "refused: view, needs act"},
		{"network, act read of live", "GET", "/v1/live", func(s *Server) int {
			return do(s.DeviceHandler(), "GET", "/v1/live", "", map[string]string{"Device": "panel"}).Code
		}, "panel", "refused: act, needs admin"},
		{"Deck Link, view focus", "POST", "/v1/agents/a1/focus", func(s *Server) int {
			board := devices.Device{Name: "board", Scope: devices.View}
			code, _ := s.BoardCall(board, agentfocus.AgentFocusCommand{AgentID: "a1", Caller: deviceCaller(board)}, nil)
			return code
		}, "board", "refused: view, needs act"},
		{"Deck Link, act read of live", "GET", "/v1/live", func(s *Server) int {
			board := devices.Device{Name: "board", Scope: devices.Act}
			code, _ := s.BoardCall(board, sessionlist.SessionListQuery{Caller: deviceCaller(board)}, nil)
			return code
		}, "board", "refused: act, needs admin"},
		{"a device, act unknown change", "POST", "/v1/agents/a1/explode", func(s *Server) int {
			code, _ := asDevice(s, devices.Device{Name: "board", Scope: devices.Act}, "POST", "/v1/agents/a1/explode", nil)
			return code
		}, "board", "refused: act, needs admin"},
		{"Deck Link, act dismiss (bus route)", "POST", "/v1/agents/a1/dismiss", func(s *Server) int {
			board := devices.Device{Name: "board", Scope: devices.Act}
			code, _ := s.BoardCall(board, agentdismiss.AgentDismissCommand{AgentID: "a1", Caller: deviceCaller(board)}, nil)
			return code
		}, "board", "refused: act, needs admin"},
		{"MCP, view token prompt", "POST", "/v1/agents/a1/prompt", func(s *Server) int {
			if _, err := toolSendPrompt(s, token, mcpArgs{"agent_id": "a1", "text": "hi"}); err == nil {
				return 200
			}
			return 403
		}, "mcp:looker", "refused: view, needs act"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newTestServer()
			if code := c.run(s); code != 403 {
				t.Fatalf("got %d, want 403", code)
			}
			want := devices.AuditEntry{Device: c.who, Action: c.method + " " + c.path, Status: 403, Detail: c.detail}
			got := auditLines(t, s)
			if len(got) != 1 {
				t.Fatalf("audit: %+v, want one line %+v", got, want)
			}
			got[0].Time = want.Time
			if got[0] != want {
				t.Errorf("audit: %+v, want %+v", got[0], want)
			}
		})
	}
}

// A request within the caller's scope writes no refusal line.
func TestAllowedLeavesNoRefusal(t *testing.T) {
	s, _ := newTestServer()
	do(s.DeviceHandler(), "POST", "/v1/agents/a1/focus", "", map[string]string{"Device": "panel"})
	panel := devices.Device{Name: "board", Scope: devices.Act}
	s.BoardCall(panel, agentfocus.AgentFocusCommand{AgentID: "a1", Caller: deviceCaller(panel)}, nil)
	viewer := devices.Device{Name: "board", Scope: devices.View}
	s.BoardCall(viewer, deckstate.DeckStateQuery{Caller: deviceCaller(viewer)}, nil)
	for _, e := range auditLines(t, s) {
		if e.Status == 403 || strings.HasPrefix(e.Detail, "refused") {
			t.Errorf("an allowed request was audited as refused: %+v", e)
		}
	}
}

// An MCP tool that needs admin, refused to an act token, is audited under
// the token's name, and says what the token lacks.
func TestMCPAdminToolRefusalsAreAudited(t *testing.T) {
	s, _, tok := newMCPServer(t)
	h := s.LocalHandler()
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"start_agent", map[string]any{"folder": t.TempDir()}},
		{"restart_agent", map[string]any{"agent_id": "a1"}},
		{"restart_idle_agents", nil},
		{"create_project", map[string]any{"name": "garden", "folders": []string{"/work/garden"}}},
		{"update_project", map[string]any{"project": "docs", "name": "handbook"}},
		{"remove_project", map[string]any{"project": "docs"}},
	} {
		_, out := rpc(h, "/mcp", tok["doer"], call(c.tool, c.args))
		if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, "mcp:doer may act, "+c.tool+" needs admin") {
			t.Errorf("%s from an act token: %s", c.tool, text)
		}
	}
	var got []string
	for _, e := range auditLines(t, s) {
		if e.Device != "mcp:doer" || e.Status != 403 || e.Detail != "refused: act, needs admin" {
			t.Errorf("audit: %+v", e)
		}
		got = append(got, e.Action)
	}
	want := []string{"mcp start_agent", "mcp restart_agent", "mcp restart_idle_agents", "mcp create_project", "mcp update_project", "mcp remove_project"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("audit actions %v, want %v", got, want)
	}
}

// The refusal line names the caller as its other lines do: an MCP token
// bound to an agent with that agent, a caller from another machine with its
// machine. Its device name alone would hide who asked.
func TestRefusalNamesTheWholeCaller(t *testing.T) {
	for _, c := range []struct {
		name string
		d    devices.Device
		want string
	}{
		{"agent-bound token", devices.Device{Name: "mcp:ci", Scope: devices.View, As: access.Token("ci", "k3f9a2")}, "mcp:ci/k3f9a2"},
		{"from another machine", devices.Device{Name: "panel", Scope: devices.View, As: access.Caller{Kind: access.KindDevice, Name: "panel"}.At("studio")}, "panel@studio"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newTestServer()
			if _, err := toolInterrupt(s, c.d, mcpArgs{"agent_id": "a1"}); err == nil {
				t.Fatal("interrupt let a view caller through")
			}
			if _, err := toolStartAgent(s, c.d, mcpArgs{"folder": "/work/new"}); err == nil {
				t.Fatal("start_agent let a view caller through")
			}
			got := auditLines(t, s)
			if len(got) != 2 || got[0].Device != c.want || got[1].Device != c.want {
				t.Errorf("audit: %+v, want both lines by %s", got, c.want)
			}
		})
	}
}

// A refused request with a path of about 1 MB writes a line of a few
// hundred bytes, which says it was cut and how long the path was.
func TestRefusalLineIsCapped(t *testing.T) {
	s, _ := newTestServer()
	long := "/v1/" + strings.Repeat("x", 1<<20)
	if w := do(s.DeviceHandler(), "POST", long, "", map[string]string{"Device": "viewer"}); w.Code != 403 {
		t.Fatalf("got %d", w.Code)
	}
	// An MCP token's call names a path of about 1 MB too (an agent id that
	// long): its refusal is cut the same way.
	looker := devices.Device{Name: "mcp:looker", Scope: devices.View, As: access.Token("looker", "")}
	if _, err := toolInterrupt(s, looker, mcpArgs{"agent_id": strings.Repeat("x", 1<<20)}); err == nil {
		t.Fatal("interrupt let a view token through")
	}
	b, _ := os.ReadFile(s.Audit.Path)
	if len(b) > 2*(devices.MaxAuditField+300) {
		t.Errorf("audit.log is %d bytes for two refusals", len(b))
	}
	got := auditLines(t, s)
	if len(got) != 2 {
		t.Fatalf("audit: %d lines", len(got))
	}
	for _, e := range got {
		full := len("POST " + long)
		if e.Device == "mcp:looker" {
			full = len("POST /v1/agents/" + strings.Repeat("x", 1<<20) + "/interrupt")
		}
		if !strings.HasPrefix(e.Action, "POST /v1/") || !strings.HasSuffix(e.Action, " [cut: "+strconv.Itoa(full)+" bytes]") {
			t.Errorf("action %.80q... (%d bytes)", e.Action, len(e.Action))
		}
	}
}
