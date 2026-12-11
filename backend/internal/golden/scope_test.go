package golden

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/server"
)

// serverSource is where the /v1 routes are registered today.
const serverSource = "../server"

// call is one request a golden makes: a path with the fixture's ids in it
// and a body that a caller with enough scope gets through with.
type call struct{ path, body string }

// routeCalls has a call for every /v1 route the server registers. A route
// that isn't here fails TestRouteScopes: add it, run -update, and check
// the scope it got.
var routeCalls = map[string]call{
	"GET /v1/state":                           {"", ""},
	"GET /v1/events":                          {"", ""},
	"GET /v1/map":                             {"", ""},
	"PUT /v1/map/positions":                   {"", `{"zoom": 1}`},
	"GET /v1/machines":                        {"", ""},
	"GET /v1/links":                           {"", ""},
	"PUT /v1/links/{a}/{b}":                   {"", ""},
	"DELETE /v1/links/{a}/{b}":                {"", ""},
	"PUT /v1/agents/{id}/rank":                {"", `{"rank": 60}`},
	"PUT /v1/agents/{id}/project":             {"", `{"project": "docs"}`},
	"POST /v1/stash":                          {"", `{"ids": []}`},
	"POST /v1/magic/view":                     {"", `{"ids": ["k3f9a2"]}`},
	"POST /v1/agents/{id}/answer":             {"/v1/agents/" + asking + "/answer", `{"promptId": "p1", "key": "1"}`},
	"POST /v1/agents/{id}/prompt":             {"", `{"text": "run the tests"}`},
	"GET /v1/agents/{id}/queue":               {"", ""},
	"POST /v1/agents/{id}/queue/{qid}/cancel": {"", ""},
	"POST /v1/agents/{id}/focus":              {"", ""},
	"POST /v1/agents/{id}/interrupt":          {"", ""},
	"POST /v1/agents/{id}/dismiss":            {"", ""},
	"POST /v1/order":                          {"", `{"ids": ["m7q2xd", "k3f9a2"]}`},
	"POST /v1/agents/{id}/move":               {"", `{"slot": 12}`},
	"POST /v1/agents/{id}/attention":          {"/v1/agents/" + asking + "/attention", `{"slot": 5}`},
	"GET /v1/hats":                            {"", ""},
	"POST /v1/hats":                           {"", `{"folder": "/work/docs", "shape": "cap", "color": "teal"}`},
	"POST /v1/agents/{id}/hat":                {"", `{"shape": "cap"}`},
	"GET /v1/live":                            {"", ""},
	"POST /v1/live/{session}/add":             {"", `{}`},
	"POST /v1/restore":                        {"", `{}`},
	"POST /v1/agents/{id}/resume":             {"/v1/agents/" + exited + "/resume", ""},
	"POST /v1/agents/{id}/pet/hatch":          {"", ""},
	"GET /v1/accounts":                        {"", ""},
	"POST /v1/agents/{id}/handoff":            {"", `{"account": "personal"}`},
}

// pathFor is the request path of a route's call.
func pathFor(route string) (method, path string) {
	method, pattern, _ := strings.Cut(route, " ")
	if c := routeCalls[route]; c.path != "" {
		return method, c.path
	}
	return method, pathOf(pattern)
}

// v1Routes walks the server's source for the /v1 routes it registers on its
// mux ("METHOD /v1/..." patterns), so a new route can't go unnoticed.
func v1Routes(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join(serverSource, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no server source in %s: %v", serverSource, err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || len(c.Args) == 0 {
				return true
			}
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle" {
				return true
			}
			lit, ok := c.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			p, _ := strconv.Unquote(lit.Value)
			if _, path, ok := strings.Cut(p, " "); ok && strings.HasPrefix(path, "/v1/") {
				seen[p] = true
			}
			return true
		})
	}
	return sorted(seen)
}

// The scope each /v1 route needs (NeedScope), and what a view, an act and
// an admin caller get from it: on the network listener (a paired device)
// and through Dispatch (Deck Link, MCP, Telegram). Each cell is a fresh
// deck, so the cells don't depend on each other.
func TestRouteScopes(t *testing.T) {
	routes := v1Routes(t)
	if len(routes) < 30 {
		t.Fatalf("found only %d /v1 routes in %s", len(routes), serverSource)
	}
	var b strings.Builder
	b.WriteString("# route | NeedScope | network listener: view act admin | Dispatch: view act admin\n")
	for _, route := range routes {
		c, ok := routeCalls[route]
		if !ok {
			t.Errorf("route %s has no call in routeCalls (scope_test.go): add one and run -update", route)
			continue
		}
		method, path := pathFor(route)
		fmt.Fprintf(&b, "%-42s %-6s |", route, server.NeedScope(method, path))
		for _, sc := range scopes {
			d := newDeck(t, false)
			r := httptest.NewRequest(method, path, strings.NewReader(c.body))
			if route == "GET /v1/events" {
				ctx, cancel := context.WithCancel(r.Context())
				cancel() // the stream sends its first state, then ends
				r = r.WithContext(ctx)
			}
			w := d.serveDevice(deviceOf[sc], r)
			fmt.Fprintf(&b, " %d", w.Code)
		}
		b.WriteString(" |")
		for _, sc := range scopes {
			if route == "GET /v1/events" {
				b.WriteString(" -") // a stream: Dispatch would wait on it for ever
				continue
			}
			d := newDeck(t, false)
			code, _ := d.srv.Dispatch(devices.Device{Name: deviceOf[sc], Scope: sc}, method, path, []byte(c.body))
			fmt.Fprintf(&b, " %d", code)
		}
		b.WriteString("\n")
	}
	for route := range routeCalls {
		if !contains(routes, route) {
			t.Errorf("routeCalls has %s, which the server no longer registers", route)
		}
	}
	// What NeedScope says for paths no route above serves: the scope comes
	// from the URL's shape, and a write is act unless its path says otherwise.
	b.WriteString("\n# NeedScope for other paths\n")
	for _, p := range []string{
		"POST /v1/anything-new", "DELETE /v1/agents/k3f9a2", "PATCH /v1/agents/k3f9a2/rank",
		"POST /v1/agents/k3f9a2/rank", "POST /v1/agents/k3f9a2/project", "PUT /v1/map/positions",
		"POST /v1/agents/w2e4r6@attic/dismiss", "POST /v1/agents/w2e4r6@attic/prompt",
		"GET /v1/live/x", "POST /v1/live", "POST /v1/links", "POST /v1/pair", "GET /v1/link",
		"GET /v1/firmware/oled-tile/1.0.0", "POST /admin/v1/agents/k3f9a2/restart", "POST /local/agents",
	} {
		m, path, _ := strings.Cut(p, " ")
		fmt.Fprintf(&b, "%-42s %s\n", p, server.NeedScope(m, path))
	}
	check(t, "scopes-http.txt", tidy(b.String()))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// mcpCalls are arguments for every MCP tool that a caller with enough scope
// gets through with. A tool that isn't here fails TestToolScopes.
var mcpCalls = map[string]map[string]any{
	"list_agents":         {},
	"get_agent":           {"agent_id": idle},
	"send_prompt":         {"agent_id": idle, "text": "run the tests", "mode": "now"},
	"list_queue":          {"agent_id": idle},
	"cancel_queued":       {"agent_id": idle, "queue_id": "q0none"},
	"answer":              {"agent_id": asking, "prompt_id": "p1", "key": "1"},
	"interrupt":           {"agent_id": busy},
	"start_agent":         {"folder": "/work/new"},
	"list_sessions":       {},
	"add_session":         {"session_id": "5e551011-aaaa-4bbb-8ccc-dddddddddddd"},
	"get_hierarchy":       {"agent_id": idle},
	"link_agents":         {"agent_id": idle, "other_id": busy},
	"unlink_agents":       {"agent_id": idle, "other_id": busy},
	"set_rank":            {"agent_id": busy, "rank": 40},
	"set_project":         {"agent_id": busy, "project": "docs"},
	"restart_agent":       {"agent_id": idle},
	"restart_idle_agents": {"dry_run": true},
	"list_projects":       {},
	"create_project":      {"name": "garden", "folders": []any{"/work/garden"}},
	"update_project":      {"project": "docs", "name": "handbook"},
	"remove_project":      {"project": "docs"},
}

// tool is a row of tools/list.
type tool struct {
	Name        string
	Annotations struct{ ReadOnlyHint bool }
}

// tools is tools/list, as an MCP client sees it.
func tools(t *testing.T, d *deck) []tool {
	t.Helper()
	w := d.webWith("POST", "/mcp", `{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}`,
		map[string]string{"Authorization": "Bearer " + d.tokens["looker"], "Content-Type": "application/json"})
	var out struct {
		Result struct{ Tools []tool }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Result.Tools) == 0 {
		t.Fatalf("tools/list: %d %s", w.Code, w.Body)
	}
	return out.Result.Tools
}

// toolNames is the names in tools/list.
func toolNames(t *testing.T, d *deck) []string {
	var names []string
	for _, x := range tools(t, d) {
		names = append(names, x.Name)
	}
	return names
}

// What each MCP tool answers a view, an act and an admin token: "ok" or
// its error. Most tools go through Dispatch (NeedScope); start_agent, the
// restart tools and the project tools check the scope themselves. Called
// over /mcp, without a calling agent, and over /local/mcp as an agent (the
// agent's name in the refusal, mcp:<token>/<agent>, is written mcp:<token>;
// a second line shows where the two differ otherwise).
func TestToolScopes(t *testing.T) {
	names := toolNames(t, newDeck(t, false))
	var b strings.Builder
	for _, name := range names {
		args, ok := mcpCalls[name]
		if !ok {
			t.Errorf("tool %s has no arguments in mcpCalls (scope_test.go): add them and run -update", name)
			continue
		}
		var other []string
		fmt.Fprintf(&b, "%s:", name)
		for i, sc := range scopes {
			var res [2]string
			for j, via := range []string{"", idle} {
				text, isErr := newDeck(t, false).mcp(tokenOf[sc], via, name, args)
				res[j] = "ok"
				if isErr {
					res[j] = strings.ReplaceAll(text, "mcp:"+tokenOf[sc]+"/"+idle+" ", "mcp:"+tokenOf[sc]+" ")
				}
			}
			sep := ";"
			if i == 0 {
				sep = ""
			}
			fmt.Fprintf(&b, "%s %s: %s", sep, sc, res[0])
			if res[1] != res[0] {
				other = append(other, fmt.Sprintf("  over /local/mcp as %s, %s: %s\n", idle, sc, res[1]))
			}
		}
		b.WriteString("\n" + strings.Join(other, ""))
	}
	for name := range mcpCalls {
		if !contains(names, name) {
			t.Errorf("mcpCalls has %s, which tools/list no longer has", name)
		}
	}
	check(t, "scopes-mcp.txt", tidy(b.String()))
}
