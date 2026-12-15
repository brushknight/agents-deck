package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/devices"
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
// caller, the request, 403 and what it lacks: on the network listener and
// through Dispatch (Deck Link, MCP, Telegram, another machine) alike, for a
// listed route, a read and a change no route is listed for.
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
		{"Dispatch, view focus", "POST", "/v1/agents/a1/focus", func(s *Server) int {
			code, _ := s.Dispatch(devices.Device{Name: "board", Scope: devices.View}, "POST", "/v1/agents/a1/focus", nil)
			return code
		}, "board", "refused: view, needs act"},
		{"Dispatch, act read of live", "GET", "/v1/live", func(s *Server) int {
			code, _ := s.Dispatch(devices.Device{Name: "board", Scope: devices.Act}, "GET", "/v1/live?x=1", nil)
			return code
		}, "board", "refused: act, needs admin"},
		{"Dispatch, act unknown change", "POST", "/v1/agents/a1/explode", func(s *Server) int {
			code, _ := s.Dispatch(devices.Device{Name: "board", Scope: devices.Act}, "POST", "/v1/agents/a1/explode", nil)
			return code
		}, "board", "refused: act, needs admin"},
		{"Dispatch, act dismiss (bus route)", "POST", "/v1/agents/a1/dismiss", func(s *Server) int {
			code, _ := s.Dispatch(devices.Device{Name: "board", Scope: devices.Act}, "POST", "/v1/agents/a1/dismiss", nil)
			return code
		}, "board", "refused: act, needs admin"},
		{"Dispatch, view MCP token prompt", "POST", "/v1/agents/a1/prompt", func(s *Server) int {
			code, _ := s.Dispatch(token, "POST", "/v1/agents/a1/prompt", []byte(`{"text": "hi"}`))
			return code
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
	s.Dispatch(devices.Device{Name: "board", Scope: devices.Act}, "POST", "/v1/agents/a1/focus", nil)
	s.Dispatch(devices.Device{Name: "board", Scope: devices.View}, "GET", "/v1/state", nil)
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
