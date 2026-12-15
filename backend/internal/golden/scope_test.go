package golden

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/devices"
	"github.com/brushknight/agents-deck/backend/internal/server"
)

// sources are the folders the daemon and agentctl are built from: a route
// can be registered anywhere in them.
var sources = []string{"..", "../../cmd"}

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

// methodPath is a route as a whole string literal: "METHOD /v1/...", and
// nothing after it (an error text or a log line that starts with a route is
// not one).
var methodPath = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE) (/v1/\S*)$`)

// notRoutes are the /v1 literals in the source that aren't a route of the
// API's mux, and why. A new one fails TestRouteScopes until it is here or
// has a row in routeCalls.
var notRoutes = map[string]string{
	"/v1/":                               "a prefix: the socket hands /v1/ to the API; the diagnostics keep /v1/ paths",
	"/v1/agents/":                        "a prefix: agent paths are built from it",
	"/v1/live/":                          "a prefix (NeedScope)",
	"/v1/links/":                         "a prefix (NeedScope, the MCP link tools)",
	"/v1/firmware/":                      "a prefix: a board's firmware download (below)",
	"GET /v1/firmware/{board}/{version}": "a board's firmware download, served before the mux (DeviceFirmware); boards only",
	"/v1/pair":                           "POST /v1/pair, served before the certificate check: TestAuditMore pins it",
	"/v1/link":                           "GET /v1/link, a board's Deck Link session over Wi-Fi: a transport, not an endpoint",
	"GET /v1/agents/{id}":                "the agentget query's name (one agent, as MCP's get_agent reads it): no web route serves it",
}

// v1Routes reads every string literal in the daemon's and agentctl's source
// (any package, any position: a call, a const, a table, a helper's
// argument) for "METHOD /v1/..." routes. A literal "/v1/..." with no method
// (or " /v1/...", joined to http.MethodPost) must be the path of one of
// those routes, or in notRoutes: a route registered without a method, or
// with its method joined in, fails here too.
//
// A pattern built at run time can't be found by reading literals: a const
// prefix joined in ("POST "+agentsPrefix+"{id}/wipe"), fmt.Sprintf, or a
// method-less path beside a GET of the same path. The transports lane
// registers the routes from one table that this test will read instead.
func v1Routes(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	routes, bare, used := map[string]bool{}, map[string]string{}, map[string]bool{}
	for _, dir := range sources {
		err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case e.IsDir() && e.Name() == "golden":
				return filepath.SkipDir
			case e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, _ := strconv.Unquote(lit.Value)
				for _, part := range strings.Split(s, " | ") {
					part = strings.TrimSpace(part)
					if m := methodPath.FindStringSubmatch(part); m != nil {
						if r := m[1] + " " + m[2]; notRoutes[r] != "" {
							used[r] = true
						} else {
							routes[r] = true
						}
					} else if strings.HasPrefix(part, "/v1/") {
						part, _, _ = strings.Cut(part, "?") // a client's path with a query
						bare[part] = fset.Position(lit.Pos()).String()
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for lit, at := range bare {
		if notRoutes[lit] != "" {
			used[lit] = true
			continue
		}
		found := false
		for r := range routes {
			_, pattern, _ := strings.Cut(r, " ")
			found = found || patternRE(pattern).MatchString(lit)
		}
		if !found {
			t.Errorf("%s: %q is a /v1 path no \"METHOD /v1/...\" route has: register routes with their method, "+
				"add a row to routeCalls, or say in notRoutes (scope_test.go) why it isn't a route", at, lit)
		}
	}
	for lit := range notRoutes {
		if !used[lit] {
			t.Errorf("notRoutes has %q, which the source no longer has", lit)
		}
	}
	return sorted(routes)
}

// Every /v1 route the server registers has a row in the endpoint table of
// docs/protocol.md, and every row there is a route the server registers (or
// in notRoutes, served outside the mux). The Deck Link parity test
// (internal/link) reads the table, so a route missing from it would skip
// that test too.
func TestRoutesInProtocolDoc(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| (GET|POST|PUT|PATCH|DELETE) \\| `(/v1/[^`]+)` \\|").FindAllStringSubmatch(string(doc), -1) {
		rows[m[1]+" "+m[2]] = true
	}
	routes := v1Routes(t)
	for _, r := range routes {
		if !rows[r] {
			t.Errorf("route %s has no row in docs/protocol.md's endpoint table", r)
		}
	}
	for r := range rows {
		if !contains(routes, r) && notRoutes[r] == "" {
			t.Errorf("docs/protocol.md has a row for %s, which the server doesn't register", r)
		}
	}
}

// patternRE matches the paths of a route pattern ("/v1/agents/{id}/move").
func patternRE(pattern string) *regexp.Regexp {
	return regexp.MustCompile("^" + regexp.MustCompile(`\\\{[a-z]+\\\}`).ReplaceAllString(regexp.QuoteMeta(pattern), `[^/]+`) + "$")
}

// The scope each /v1 route needs (NeedScope), and what a view, an act and
// an admin caller get from it: on the network listener (a paired device)
// and through Dispatch (Deck Link, MCP, Telegram). Each cell is a fresh
// deck, so the cells don't depend on each other.
func TestRouteScopes(t *testing.T) {
	routes := v1Routes(t)
	if len(routes) < 30 {
		t.Fatalf("found only %d /v1 routes in %v", len(routes), sources)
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

// What each MCP tool answers a view, an act and an admin token: "ok" or
// its error. Most tools go through Dispatch (NeedScope); start_agent, the
// restart tools and the project tools check the scope themselves. Called
// over /mcp, without a calling agent, and over /local/mcp as an agent (the
// agent's name in the refusal, mcp:<token>/<agent>, is written mcp:<token>;
// a second line shows where the two differ otherwise).
func TestToolScopes(t *testing.T) {
	var names []string
	for _, x := range tools(t, newDeck(t, false)) {
		names = append(names, x.Name)
	}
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

// A route's scope can't be dodged by how its path is written: one letter of
// it percent-encoded, or a query added. A caller one scope short gets 403,
// on the network listener and through Dispatch (Deck Link, MCP, Telegram,
// another machine), for every route that needs more than view.
func TestEncodedPathScopes(t *testing.T) {
	below := map[devices.Scope]devices.Scope{devices.Act: devices.View, devices.Admin: devices.Act}
	n := 0
	for _, route := range v1Routes(t) {
		method, path := pathFor(route)
		short, ok := below[server.NeedScope(method, path)]
		if !ok || route == "GET /v1/events" {
			continue
		}
		for _, odd := range []string{encodeOne(path), path + "?x=1"} {
			n++
			d := newDeck(t, false)
			r := httptest.NewRequest(method, odd, strings.NewReader(routeCalls[route].body))
			if w := d.serveDevice(deviceOf[short], r); w.Code != http.StatusForbidden {
				t.Errorf("%s as %s on the network listener: %d %s", odd, short, w.Code, w.Body)
			}
			if code, out := d.srv.Dispatch(devices.Device{Name: deviceOf[short], Scope: short}, method, odd, []byte(routeCalls[route].body)); code != http.StatusForbidden {
				t.Errorf("%s as %s through Dispatch: %d %s", odd, short, code, out)
			}
		}
	}
	if n < 20 {
		t.Fatalf("only %d probes", n)
	}
}

// encodeOne percent-encodes the last letter of path ("/v1/agents/k3f9a2/rank"
// becomes "/v1/agents/k3f9a2/ran%6B").
func encodeOne(path string) string {
	i := strings.LastIndexFunc(path, func(r rune) bool { return r >= 'a' && r <= 'z' })
	return path[:i] + fmt.Sprintf("%%%02X", path[i]) + path[i+1:]
}
