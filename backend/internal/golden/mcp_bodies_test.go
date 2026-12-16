package golden

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
)

// since is how long an agent has had its status: the clock's.
var since = regexp.MustCompile(`"for":"[^"]*"`)

// waited is how long a waiting agent has waited, in get_hierarchy: the clock's.
var waited = regexp.MustCompile(`waited \S+`)

// rpc sends one JSON-RPC request with a token over /mcp, or over
// /local/mcp with the headers in hdr, and returns the answer's body.
func (d *deck) rpc(token, path, method string, params any, hdr map[string]string) []byte {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	h := map[string]string{"Authorization": "Bearer " + d.tokens[token], "Content-Type": "application/json"}
	for k, v := range hdr {
		h[k] = v
	}
	if path == "/local/mcp" {
		return d.local("POST", path, string(b), h).Body.Bytes()
	}
	return d.webWith("POST", path, string(b), h).Body.Bytes()
}

// callAs is a tools/call over path with hdr: "ok: <text>" or "error: <text>",
// on one line.
func (d *deck) callAs(path string, hdr map[string]string, tool string, args map[string]any) string {
	var out struct {
		Result struct {
			Content []struct{ Text string }
			IsError bool
		}
		Error *struct{ Message string }
	}
	raw := d.rpc("chief", path, "tools/call", map[string]any{"name": tool, "arguments": args}, hdr)
	if err := json.Unmarshal(raw, &out); err != nil || out.Error != nil || len(out.Result.Content) == 0 {
		return "rpc: " + body(raw)
	}
	res := "ok"
	if out.Result.IsError {
		res = "error"
	}
	text := out.Result.Content[0].Text
	if c := firstLine(text); json.Valid([]byte(text)) || !strings.Contains(strings.TrimSpace(text), "\n") {
		return res + ": " + c
	}
	return res + ": " + waited.ReplaceAllString(strings.ReplaceAll(strings.TrimSpace(text), "\n", " / "), "waited <since>") // get_hierarchy's tree

}

// edit is one call of the link and rank edit rule (server/links.go).
type edit struct {
	local bool              // over /local/mcp (agentctl mcp), else /mcp
	hdr   map[string]string // who the caller says it is
	tool  string
	args  map[string]any
	read  string // what shows the effect: a GET path, "rank <id>" or "project <id>"
}

func as(id string) map[string]string { return map[string]string{server.AgentHeader: id} }

var bySession = map[string]string{server.SessionHeader: "0b7c1a52-1111-4222-8333-944455556666"} // k3f9a2's

var edits = []edit{
	// An agent edits agents ranked below it, and itself (h0m3l4 ranks 20, m7q2xd 50, k3f9a2 70).
	{local: true, hdr: as(exited), tool: "link_agents", args: map[string]any{"agent_id": idle, "other_id": busy}, read: "/v1/links"},
	{local: true, hdr: as(exited), tool: "set_rank", args: map[string]any{"agent_id": exited, "rank": 30}, read: "rank " + exited},
	{local: true, hdr: as(exited), tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 10}, read: "rank " + busy},
	{local: true, hdr: as(exited), tool: "set_project", args: map[string]any{"agent_id": idle, "project": "docs"}, read: "project " + idle},
	{local: true, hdr: as(idle), tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 80}, read: "rank " + busy},
	{local: true, hdr: as(idle), tool: "set_rank", args: map[string]any{"agent_id": exited, "rank": 10}, read: "rank " + exited},
	{local: true, hdr: as(idle), tool: "set_rank", args: map[string]any{"agent_id": idle, "rank": 60}, read: "rank " + idle},
	{local: true, hdr: as(idle), tool: "link_agents", args: map[string]any{"agent_id": busy, "other_id": exited}, read: "/v1/links"},
	{local: true, hdr: as(exited), tool: "link_agents", args: map[string]any{"agent_id": exited, "other_id": idle}, read: "/v1/links"},
	{local: true, hdr: as(idle), tool: "set_project", args: map[string]any{"agent_id": busy, "project": "docs"}, read: "project " + busy},
	{local: true, hdr: bySession, tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 10}, read: "rank " + busy},
	{local: true, hdr: as(nobody), tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 10}, read: "rank " + busy},
	// /mcp has no calling agent, whatever the headers say.
	{hdr: as(idle), tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 10}, read: "rank " + busy},
	{hdr: bySession, tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 10}, read: "rank " + busy},
}

// readBack is what edit.read names: a GET's body, or an agent's rank or project.
func readBack(t *testing.T, d *deck, what string) string {
	if strings.HasPrefix(what, "/") {
		return body(d.local("GET", what, "", nil).Body.Bytes())
	}
	field, id, _ := strings.Cut(what, " ")
	var st struct {
		Agents []struct {
			ID      string
			Rank    int
			Project *struct{ Name string }
		}
	}
	if err := json.Unmarshal(d.local("GET", "/v1/state", "", nil).Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	for _, a := range st.Agents {
		if a.ID == id && field == "rank" {
			return fmt.Sprintf("%s rank %d", id, a.Rank)
		}
		if a.ID == id && a.Project != nil {
			return fmt.Sprintf("%s project %s", id, a.Project.Name)
		}
	}
	return id + " not found"
}

// What MCP says beyond the audit: initialize, tools/list (names,
// descriptions, schemas), the read tools' answers, and the edit rule's
// answers and their effect.
func TestMCPBodies(t *testing.T) {
	var b strings.Builder
	d := newDeck(t, false)
	n := &ids{}
	n.add(queueOne(d))
	linkOne(d)
	init := d.rpc("chief", "/mcp", "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "golden", "version": "1"}}, nil)
	fmt.Fprintf(&b, "# initialize, admin token\n%s\n", body(init))

	b.WriteString("\n# tools/list, a tool per line\n")
	var list struct {
		Result struct{ Tools []json.RawMessage }
	}
	if err := json.Unmarshal(d.rpc("looker", "/mcp", "tools/list", nil, nil), &list); err != nil || len(list.Result.Tools) == 0 {
		t.Fatalf("tools/list: %v", err)
	}
	for _, x := range list.Result.Tools {
		var c bytes.Buffer
		_ = json.Compact(&c, x)
		b.WriteString(c.String() + "\n")
	}

	b.WriteString("\n# the read tools, admin token, on the fixture with one queued prompt and one link\n")
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"list_agents", nil}, {"get_agent", map[string]any{"agent_id": asking}}, {"list_queue", map[string]any{"agent_id": busy}},
		{"list_sessions", nil}, {"get_hierarchy", map[string]any{"agent_id": idle}}, {"list_projects", nil},
	} {
		fmt.Fprintf(&b, "%s %s -> %s\n", c.tool, argsLine(c.args), n.name(masked(since.ReplaceAllString(d.callAs("/mcp", nil, c.tool, c.args), `"for":"<since>"`))))
	}

	b.WriteString("\n# the edit rule, admin token: who calls, the answer, and what a read shows after it\n")
	for _, e := range edits {
		d := newDeck(t, false)
		path := "/mcp"
		if e.local {
			path = "/local/mcp"
		}
		who := path
		for _, k := range sorted(e.hdr) {
			who += " " + k + "=" + e.hdr[k]
		}
		fmt.Fprintf(&b, "== %s: %s %s\n  %s\n", who, e.tool, argsLine(e.args), d.callAs(path, e.hdr, e.tool, e.args))
		if e.read != "" {
			fmt.Fprintf(&b, "  then %s\n", readBack(t, d, e.read))
		}
	}
	check(t, "mcp.txt", tidy(b.String()))
}
