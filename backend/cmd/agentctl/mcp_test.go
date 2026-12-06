package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

type nopCtl struct{}

func (nopCtl) Answer(string, string, string) error { return nil }
func (nopCtl) Focus(string) error                  { return nil }
func (nopCtl) Interrupt(string) error              { return nil }
func (nopCtl) Dismiss(string) error                { return nil }
func (nopCtl) Resume(string) error                 { return nil }

// The stdio transport needs a token like HTTP does: the service checks it on
// the unix socket (POST /local/mcp) with the same lookup and scopes.
func TestMCPStdioNeedsToken(t *testing.T) {
	st := store.New("", "test", "0")
	st.Add(&store.Entry{A: model.Agent{ID: "a1", Title: "one", Status: model.Idle}})
	dir := t.TempDir()
	srv := &server.Server{Store: st, Ctl: nopCtl{}, Tokens: &devices.Tokens{Path: filepath.Join(dir, "mcp-tokens.json")},
		Audit: &devices.Audit{Path: filepath.Join(dir, "audit.log")}}
	good, _, _ := srv.Tokens.Create("main", devices.Act)
	old, _, _ := srv.Tokens.Create("old", devices.Act)
	_ = srv.Tokens.Revoke("old")
	h := srv.UnixHandler(nil)
	post := func(body []byte, token string) (int, []byte, error) {
		r := httptest.NewRequest(http.MethodPost, "/local/mcp", bytes.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes(), nil
	}
	session := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_agents","arguments":{}}}
`
	lines := func(token string) []map[string]any {
		var out bytes.Buffer
		if err := mcpStdio(strings.NewReader(session), &out, token, post); err != nil {
			t.Fatal(err)
		}
		var res []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatalf("not JSON: %q", l)
			}
			res = append(res, m)
		}
		return res
	}
	for why, token := range map[string]string{"no token": "", "revoked token": old, "wrong token": "adk_nope"} {
		res := lines(token)
		if len(res) != 2 {
			t.Fatalf("%s: %v", why, res)
		}
		e, _ := res[0]["error"].(map[string]any)
		if e == nil || !strings.Contains(e["message"].(string), "agentctl mcp token create") || res[0]["id"].(float64) != 1 {
			t.Errorf("%s: initialize %v", why, res[0])
		}
	}
	res := lines(good)
	if len(res) != 2 || res[0]["result"] == nil || !strings.Contains(asText(res[1]), `"id": "a1"`) {
		t.Fatalf("good token: %v", res)
	}

	// Without the service: a plain JSON-RPC error, still one line per request.
	var out bytes.Buffer
	_ = mcpStdio(strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"ping"}`+"\n"), &out, good,
		func([]byte, string) (int, []byte, error) { return 0, nil, errors.New("no socket") })
	if !strings.Contains(out.String(), `"id":9`) || !strings.Contains(out.String(), "agentctl status") {
		t.Fatalf("service down: %s", out.String())
	}
}

func asText(m map[string]any) string {
	res, _ := m["result"].(map[string]any)
	c, _ := res["content"].([]any)
	if len(c) == 0 {
		return ""
	}
	s, _ := c[0].(map[string]any)["text"].(string)
	return s
}

// agentctl mcp labels its calls with the agent the deck started it in
// (AGENTSDECK_AGENT_ID), its Claude session and its folder; outside one it
// sends no label.
func TestMCPRequestSender(t *testing.T) {
	r := mcpRequest([]byte(`{}`), "tok", mcpCaller{agent: "k3f9a2", session: "5e55a000-0000-4000-8000-00000000000c", cwd: "/work/garden"})
	if got := r.Header.Get(server.AgentHeader); got != "k3f9a2" {
		t.Errorf("sender header %q", got)
	}
	if r.Header.Get(server.SessionHeader) != "5e55a000-0000-4000-8000-00000000000c" || r.Header.Get(server.CwdHeader) != "/work/garden" {
		t.Errorf("session and folder headers: %v", r.Header)
	}
	if r.Header.Get("Authorization") != "Bearer tok" || r.URL.Path != "/local/mcp" {
		t.Errorf("request: %v %v", r.URL, r.Header)
	}
	r = mcpRequest([]byte(`{}`), "tok", mcpCaller{})
	for _, h := range []string{server.AgentHeader, server.SessionHeader, server.CwdHeader} {
		if r.Header.Get(h) != "" {
			t.Errorf("no caller, but %s: %q", h, r.Header.Get(h))
		}
	}
	// A folder a header can't carry is left out; the call still goes.
	if r := mcpRequest([]byte(`{}`), "tok", mcpCaller{cwd: "/work/a\nb"}); r.Header.Get(server.CwdHeader) != "" {
		t.Errorf("a folder with a newline went in a header")
	}
}

// The deck id comes from AGENTSDECK_AGENT_ID, else AGENTSTERM_ID (agents an
// older deck started).
func TestCallerFromEnv(t *testing.T) {
	wd := func() (string, error) { return "/work/garden", nil }
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c := callerFromEnv(env(map[string]string{server.AgentIDEnv: "k3f9a2", server.LegacyAgentIDEnv: "old001", server.SessionIDEnv: "s-1"}), wd)
	if c != (mcpCaller{agent: "k3f9a2", session: "s-1", cwd: "/work/garden"}) {
		t.Errorf("caller %+v", c)
	}
	if c := callerFromEnv(env(map[string]string{server.LegacyAgentIDEnv: "old001"}), wd); c.agent != "old001" {
		t.Errorf("legacy id: %+v", c)
	}
	if c := callerFromEnv(env(nil), func() (string, error) { return "", os.ErrNotExist }); c != (mcpCaller{}) {
		t.Errorf("nothing known: %+v", c)
	}
}
