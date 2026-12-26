package server

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	readdeck "github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/mcp"
)

// The tools that stand for a web API route, with arguments that get past
// the tool's own reading, the route (its audit action) and what it needs.
var routedTools = []struct {
	tool   string
	args   map[string]any
	action string
	need   string
}{
	{"send_prompt", map[string]any{"agent_id": "a1", "text": "made-up task", "mode": "now"}, "POST /v1/agents/a1/prompt", "act"},
	{"answer", map[string]any{"agent_id": "a1", "prompt_id": "p1", "key": "1"}, "POST /v1/agents/a1/answer", "act"},
	{"interrupt", map[string]any{"agent_id": "a1"}, "POST /v1/agents/a1/interrupt", "act"},
	{"cancel_queued", map[string]any{"agent_id": "a1", "queue_id": "qzzzzzz"}, "POST /v1/agents/a1/queue/qzzzzzz/cancel", "act"},
	{"add_session", map[string]any{"session_id": "s1"}, "POST /v1/live/s1/add", "admin"},
	{"link_agents", map[string]any{"agent_id": "a1", "other_id": "busy"}, "PUT /v1/links/a1/busy", "admin"},
	{"unlink_agents", map[string]any{"agent_id": "a1", "other_id": "busy"}, "DELETE /v1/links/a1/busy", "admin"},
	{"set_rank", map[string]any{"agent_id": "a1", "rank": 60}, "PUT /v1/agents/a1/rank", "admin"},
	{"set_project", map[string]any{"agent_id": "a1", "project": ""}, "PUT /v1/agents/a1/project", "admin"},
	{"list_sessions", nil, "GET /v1/live", "admin"},
}

// notRouted are the tools that stand for no single route of the web API,
// and why: each is checked on the bus with its own line, or is a read.
var notRouted = map[string]string{
	"list_agents":         "a read: GET /v1/state, no line",
	"get_agent":           "a read: agentget, no line",
	"list_queue":          "a read: GET /v1/agents/{id}/queue, no line (routed only for another machine's agent)",
	"get_hierarchy":       "a read: the links, no line",
	"list_projects":       "a read: the project book, no line",
	"get_result":          "a read: the results queries; a diff or file read has the results service's line",
	"start_agent":         "its own MCP line (C05)",
	"restart_agent":       "its own MCP line (C05)",
	"restart_idle_agents": "its own MCP line (C05)",
	"create_project":      "its own MCP line (C05)",
	"update_project":      "its own MCP line (C05)",
	"remove_project":      "its own MCP line (C05)",
}

// recCtl records what reaches the controller.
type recCtl struct {
	mcpCtl
	mu   sync.Mutex
	acts []string
}

func (c *recCtl) note(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.acts = append(c.acts, s)
}

func (c *recCtl) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.acts...)
}

func (c *recCtl) Answer(id, p, k string) error {
	c.note("answer " + id + " " + p + " " + k)
	return nil
}
func (c *recCtl) Interrupt(id string) error { c.note("interrupt " + id); return nil }
func (c *recCtl) Focus(id string) error     { c.note("focus " + id); return nil }
func (c *recCtl) Dismiss(id string) error   { c.note("dismiss " + id); return nil }
func (c *recCtl) Prompt(id, text string, interrupt bool) error {
	c.note("prompt " + id)
	return c.mcpCtl.Prompt(id, text, interrupt)
}

// No tool reaches the deck through the web API's handlers: none of the MCP
// files names a way into the API (and nothing in the deck replays a call
// through it: TestTheAPIIsNeverReplayed), and every tool still answers.
func TestMCPToolsDontReplayTheAPI(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Projects = &fakeBook{list: []controller.ProjectInfo{{ID: "p0a1b2c3d", Name: "harbor", Folders: []string{"/work/harbor"}}}}
	h := s.LocalHandler()
	calls := map[string]map[string]any{"list_agents": nil, "get_agent": {"agent_id": "a1"}, "list_queue": {"agent_id": "a1"},
		"get_hierarchy": nil, "list_projects": nil, "start_agent": {"folder": "/work/new", "prompt": "go"}}
	for _, c := range routedTools {
		calls[c.tool] = c.args
	}
	for name, args := range calls {
		_, out := rpc(h, "/mcp", tok["chief"], call(name, args))
		if text, _ := toolText(t, out); strings.Contains(text, "Teapot") {
			t.Errorf("%s: %s", name, text)
		}
	}
	// And none of the MCP files (infrastructure/mcp) names a way into the API.
	fset := token.NewFileSet()
	files, _ := filepath.Glob(filepath.Join("..", "..", "mcp", "*.go"))
	if len(files) < 5 {
		t.Fatalf("found only %d MCP files: is the test running from its folder?", len(files))
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				switch id.Name {
				case "Dispatch", "sharedAPI", "api", "apiMux", "httptest", "ServeHTTP":
					t.Errorf("%s: %s uses %s", f, fset.Position(id.Pos()), id.Name)
				}
			}
			return true
		})
	}
}

// Each routed tool reaches the controller with its own act, and writes its
// route's one line.
func TestMCPToolsSendTheirCommand(t *testing.T) {
	s, _, tok := newMCPServer(t)
	ctl := &recCtl{mcpCtl: mcpCtl{st: s.Store}}
	s.Ctl = ctl
	h := s.LocalHandler()
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
		line string
	}{
		{"send_prompt", map[string]any{"agent_id": "a1", "text": "made-up task", "mode": "now"}, "prompt a1", "POST /v1/agents/a1/prompt 204"},
		{"answer", map[string]any{"agent_id": "ask", "prompt_id": "p1", "key": "2"}, "answer ask p1 2", "POST /v1/agents/ask/answer 204"},
		{"interrupt", map[string]any{"agent_id": "busy"}, "interrupt busy", "POST /v1/agents/busy/interrupt 204"},
	} {
		before := len(auditLines(t, s))
		_, out := rpc(h, "/mcp", tok["chief"], call(c.tool, c.args))
		if text, isErr := toolText(t, out); isErr {
			t.Fatalf("%s: %s", c.tool, text)
		}
		acts := ctl.all()
		if len(acts) == 0 || acts[len(acts)-1] != c.want {
			t.Errorf("%s reached the controller as %q", c.tool, acts)
		}
		lines := auditLines(t, s)[before:]
		if len(lines) != 1 || lines[0].Action+" "+strconv.Itoa(lines[0].Status) != c.line {
			t.Errorf("%s: lines %+v", c.tool, lines)
		}
	}
}

// A routed tool beyond the token's scope is refused before anything it
// sent is read: one audit line with the route and the refusal's words, no
// traffic, nothing reaches the controller, and the caller isn't marked
// seen. Over /local/mcp the agent the caller names changes only the name on
// the line, never what the token may do.
func TestMCPRoutedRefusals(t *testing.T) {
	routed := map[string]int{}
	for i, c := range routedTools {
		routed[c.tool] = i
	}
	for _, tool := range mcpTools {
		i, ok := routed[tool.Name]
		if !ok {
			if notRouted[tool.Name] == "" {
				t.Errorf("%s is neither a routed tool nor in notRouted", tool.Name)
			}
			continue
		}
		c := routedTools[i]
		for _, who := range []string{"looker", "doer"} {
			scope := map[string]string{"looker": "view", "doer": "act"}[who]
			if scope == c.need || scope == "act" && c.need == "view" {
				continue
			}
			for _, as := range []string{"", "busy"} {
				s, _, tok := newMCPServer(t)
				ctl := &recCtl{mcpCtl: mcpCtl{st: s.Store}}
				s.Ctl = ctl
				s.Traffic = traffic.New(time.Now)
				args := map[string]any{}
				for k, v := range c.args {
					args[k] = v
				}
				if c.tool == "send_prompt" {
					args["text"] = "" // an empty prompt: the caller is refused first
				}
				h, path, hdr, by := s.LocalHandler(), "/mcp", map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + tok[who]}, "mcp:"+who
				if as != "" {
					h, path, by = s.UnixHandler(nil), "/local/mcp", by+"/"+as
					hdr[mcp.AgentHeader] = as
				}
				w := do(h, "POST", path, call(c.tool, args), hdr)
				var out map[string]any
				_ = json.Unmarshal(w.Body.Bytes(), &out)
				text, isErr := toolText(t, out)
				want := by + " may " + scope + ", this needs " + c.need + ": create a token with a wider scope in Settings, MCP"
				if !isErr || text != want {
					t.Errorf("%s as %s (%q): %q", c.tool, who, as, text)
				}
				lines := auditLines(t, s)
				if len(lines) != 1 || lines[0].Device != by || lines[0].Action != c.action || lines[0].Status != 403 ||
					lines[0].Detail != "refused: "+scope+", needs "+c.need {
					t.Errorf("%s as %s (%q): lines %+v", c.tool, who, as, lines)
				}
				if p := s.Traffic.Pairs(); len(p) != 0 || len(ctl.all()) != 0 {
					t.Errorf("%s as %s: traffic %+v, controller %q", c.tool, who, p, ctl.all())
				}
			}
		}
	}
}

// A paired device that calls a tool is marked seen once its call got past
// the scope check, as when the tools went through the API; a refused one
// isn't.
func TestMCPToolsMarkTheCallerSeen(t *testing.T) {
	for _, c := range []struct {
		dev, tool string
		args      map[string]any
		seen      bool
	}{
		{"viewer", "get_agent", map[string]any{"agent_id": "a1"}, true},
		{"viewer", "get_agent", map[string]any{"agent_id": "zz9"}, true},
		{"viewer", "list_queue", map[string]any{"agent_id": "a1"}, true},
		{"viewer", "interrupt", map[string]any{"agent_id": "a1"}, false},
		{"panel", "interrupt", map[string]any{"agent_id": "a1"}, true},
		{"panel", "set_rank", map[string]any{"agent_id": "a1", "rank": 60.0}, false},
		{"boss", "set_rank", map[string]any{"agent_id": "a1", "rank": 600.0}, true},
		{"boss", "set_rank", map[string]any{"agent_id": "a1", "rank": 1.5}, false}, // stopped at the tool's own reading
		{"panel", "answer", map[string]any{"agent_id": "a1"}, false},               // stopped at a missing argument
		{"viewer", "list_sessions", nil, false},
	} {
		s, _, _ := newMCPServer(t)
		who, _ := s.Devices.Get(c.dev)
		_, _ = mcpToolFuncs[c.tool](s, who, c.args)
		if d, _ := s.Devices.Get(c.dev); d.LastSeen.IsZero() == c.seen {
			t.Errorf("%s %s %v: seen %v", c.dev, c.tool, c.args, !d.LastSeen.IsZero())
		}
	}
}

// What the API's route read from its body still bounds a tool: a body past
// the route's limit gets the route's answer (as JSON carries the text, so
// '<' counts six bytes), and a prompt is checked only once the caller is.
func TestMCPToolsKeepTheRouteLimits(t *testing.T) {
	s, ctl, tok := newMCPServer(t)
	h := s.LocalHandler()
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"send_prompt", map[string]any{"agent_id": "a1", "text": strings.Repeat("<", 2001), "mode": "now"}, apperrors.PromptBodyHelp},
		{"send_prompt", map[string]any{"agent_id": "a1", "text": strings.Repeat("a", 4001), "mode": "now"}, "longer than 4000 bytes"},
		{"answer", map[string]any{"agent_id": "a1", "prompt_id": "p1", "key": strings.Repeat("k", 4100)}, "bad json"},
		{"set_project", map[string]any{"agent_id": "a1", "project": strings.Repeat("p", 1100)}, apperrors.ProjectBodyHelp},
		{"set_rank", map[string]any{"agent_id": "a1", "rank": 101}, "a rank is 0 to 100"},
	} {
		before := len(auditLines(t, s))
		_, out := rpc(h, "/mcp", tok["chief"], call(c.tool, c.args))
		if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s: %q", c.tool, text)
		}
		if lines := auditLines(t, s)[before:]; len(lines) != 1 || lines[0].Status != 400 {
			t.Errorf("%s: lines %+v", c.tool, lines)
		}
	}
	if len(ctl.prompted) != 0 {
		t.Errorf("typed: %q", ctl.prompted)
	}
}

// A command for an agent another action holds waits dispatchWait, then is
// refused as busy with one line, which doesn't carry the prompt.
func TestMCPHeldAgent(t *testing.T) {
	old := dispatchWait
	dispatchWait = 100 * time.Millisecond
	t.Cleanup(func() { dispatchWait = old })
	s, _, tok := newQueueServer(t, "")
	h := s.LocalHandler()
	unlock := s.Commands().Locks().Lock("a1")
	defer unlock()
	for _, tool := range []string{"send_prompt", "answer", "interrupt"} {
		args := map[string]any{"agent_id": "a1", "text": "token=s3cr3tvalue now", "mode": "now", "prompt_id": "p1", "key": "1"}
		if tool != "send_prompt" {
			delete(args, "text")
			delete(args, "mode")
		}
		before := len(auditLines(t, s))
		done := make(chan map[string]any, 1)
		go func() { _, out := rpc(h, "/mcp", tok["doer"], call(tool, args)); done <- out }()
		var out map[string]any
		select {
		case out = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no answer: the call waited past its wait", tool)
		}
		if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, "busy with another action") {
			t.Errorf("%s: %v %s", tool, isErr, text)
		}
		lines := auditLines(t, s)[before:]
		if len(lines) != 1 || lines[0].Status != 409 || lines[0].Detail != "" {
			t.Errorf("%s: lines %+v", tool, lines)
		}
	}
}

// A queued prompt's text never reaches the audit log, and list_queue gives
// it with its secrets taken out.
func TestMCPQueuedPromptIsRedacted(t *testing.T) {
	s, _, tok := newQueueServer(t, "")
	h := s.LocalHandler()
	_, out := rpc(h, "/mcp", tok["doer"], call("send_prompt", map[string]any{"agent_id": "busy", "text": "use token=s3cr3tvalue9", "mode": "queue"}))
	if text, isErr := toolText(t, out); isErr || !strings.Contains(text, `"status": "queued"`) {
		t.Fatalf("queue: %s", text)
	}
	_, out = rpc(h, "/mcp", tok["doer"], call("list_queue", map[string]any{"agent_id": "busy"}))
	if text, _ := toolText(t, out); strings.Contains(text, "s3cr3tvalue9") || !strings.Contains(text, "[redacted:") {
		t.Errorf("list_queue shows the secret: %s", text)
	}
	if b, _ := os.ReadFile(s.Audit.Path); strings.Contains(string(b), "s3cr3t") {
		t.Errorf("the audit log has the prompt: %s", b)
	}
}

// get_agent and list_agents see the deck as the caller does: the magic
// trick's giver doesn't see the agents its receiver took.
func TestMCPGetAgentAsTheCallerSees(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Deck = readdeck.New(s.Store)
	s.Deck.Magic = fixedTrick{readdeck.TrickState{On: true, Giver: "mcp:looker", Receiver: "mcp:doer", Taken: map[string]bool{"busy": true}}}
	h := s.LocalHandler()
	for who, sees := range map[string]bool{"looker": false, "doer": true, "chief": true} {
		_, out := rpc(h, "/mcp", tok[who], call("get_agent", map[string]any{"agent_id": "busy"}))
		text, isErr := toolText(t, out)
		if isErr == sees || !sees && text != "no agent busy on the deck: list_agents shows the ids" {
			t.Errorf("get_agent busy as %s: %v %s", who, isErr, text)
		}
		_, out = rpc(h, "/mcp", tok[who], call("list_agents", nil))
		if text, _ := toolText(t, out); strings.Contains(text, `"id": "busy"`) != sees {
			t.Errorf("list_agents as %s: %s", who, text)
		}
	}
}

type fixedTrick struct{ st readdeck.TrickState }

func (f fixedTrick) Trick() readdeck.TrickState { return f.st }

// A tool aimed at another machine's agent goes to that machine, as the
// API's call does: the forward line and the call's own line here, the act
// there.
func TestMCPToolsReachAnotherMachine(t *testing.T) {
	a, _, _, _, ctl := actPair(t)
	a.s.Tokens = &devices.Tokens{Path: filepath.Join(a.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	secret, _, err := a.s.Tokens.Create("planner", access.Act)
	if err != nil {
		t.Fatal(err)
	}
	chief, _, err := a.s.Tokens.Create("chief", access.Admin)
	if err != nil {
		t.Fatal(err)
	}
	a.s.LocalAddr = "127.0.0.1:7340"
	h := a.s.LocalHandler()
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"answer", map[string]any{"agent_id": "k3f9a2@a", "prompt_id": "p1", "key": "2"}, "answered k3f9a2@a with option 2"},
		{"send_prompt", map[string]any{"agent_id": "k3f9a2@a", "text": "from mcp", "mode": "now"}, "sent: k3f9a2@a has the prompt"},
		{"answer", map[string]any{"agent_id": "k3f9a2@a", "prompt_id": "p1", "key": "2"}, "prompt changed"},
		{"interrupt", map[string]any{"agent_id": "zzzzzz@nowhere"}, "no machine of this workspace has the tag in zzzzzz@nowhere"},
	} {
		_, out := rpc(h, "/mcp", secret, call(c.tool, c.args))
		if text, _ := toolText(t, out); !strings.Contains(text, c.want) {
			t.Errorf("%s: %s", c.tool, text)
		}
	}
	// The edit rule runs here before a rank goes there: a token with no
	// agent behind it can't rank anyone, and nothing is forwarded.
	_, out := rpc(h, "/mcp", chief, call("set_rank", map[string]any{"agent_id": "k3f9a2@a", "rank": 40}))
	if text, isErr := toolText(t, out); !isErr || !strings.Contains(text, "can't tell which agent is calling") {
		t.Errorf("set_rank: %s", text)
	}
	if log, _ := os.ReadFile(a.s.Audit.Path); strings.Contains(string(log), "forward PUT") {
		t.Errorf("a refused rank went to attic:\n%s", log)
	}
	answers, prompts, _ := ctl.seen()
	if len(answers) != 1 || len(prompts) != 1 || !strings.Contains(prompts[0], "from mcp") {
		t.Errorf("on attic: answers %v prompts %v", answers, prompts)
	}
	log, _ := os.ReadFile(a.s.Audit.Path)
	for _, want := range []string{`"device":"mcp:planner","action":"forward POST /v1/agents/k3f9a2@a/answer","status":204,"detail":"ran on attic"`,
		`"device":"mcp:planner","action":"POST /v1/agents/k3f9a2@a/answer","status":204`,
		`"device":"mcp:planner","action":"POST /v1/agents/zzzzzz@nowhere/interrupt","status":404`} {
		if !strings.Contains(string(log), want) {
			t.Errorf("studio's audit lacks %s:\n%s", want, log)
		}
	}
}

// An agent's text reads as JSON carried it when the tools read the deck
// through the API: a byte that isn't UTF-8 is U+FFFD, and the tools cut
// and measure it after that.
func TestMCPAgentTextAsSent(t *testing.T) {
	s, _, tok := newMCPServer(t)
	s.Store.Add(&sessions.Entry{A: model.Agent{ID: "u7f8x9", Title: "odd\xff", Status: model.Waiting, Tool: "claude",
		LastPrompt: strings.Repeat("\xfe", 120),
		Waiting:    &model.Prompt{ID: "p2", Kind: "question", Title: "pick", Detail: strings.Repeat("a\xff", 120)}}})
	h := s.LocalHandler()
	_, out := rpc(h, "/mcp", tok["looker"], call("get_agent", map[string]any{"agent_id": "u7f8x9"}))
	text, _ := toolText(t, out)
	if !strings.Contains(text, "\"title\": \"odd\uFFFD\"") || strings.Contains(text, `\ufffd`) {
		t.Errorf("get_agent: %s", text)
	}
	_, out = rpc(h, "/mcp", tok["looker"], call("list_agents", nil))
	text, _ = toolText(t, out)
	// 120 bytes read as 360: cut at 160 bytes, 53 characters; the detail is
	// past 300 bytes, so the short row leaves it out.
	if !strings.Contains(text, "\"lastPrompt\": \""+strings.Repeat("\uFFFD", 53)+"…\"") || strings.Contains(text, "a\uFFFDa") {
		t.Errorf("list_agents: %s", text)
	}
}

// oddIDs are agent ids no deck makes, around another machine's agent
// k3f9a2@a: each reads, in a path, as another route or another agent.
var oddIDs = []string{
	"k3f9a2@a/dismiss?", "k3f9a2@a/resume?", "k3f9a2@a/focus?", "k3f9a2@a/handoff?", "k3f9a2@a/pet/hatch?",
	"k3f9a2@a/../../dismiss?", "k3f9a2@a/%72ank?", "k3f9a2@a%2Fdismiss%3F", "k3f9a2?@a", "k3f9a2#@a",
	"k3f9a2@a#", "k3f9a2@a/dismiss#", "k3f9a2@a/", "k3f9a2@a/.", "k3f9a2 @a",
	"k3f9a2@a\n/dismiss", "k3f9a2\xff@a", "k3f9a2@@a", "K3F9A2@a", strings.Repeat("k", 5000) + "@a",
}

// No call with an id no deck makes reaches another machine, from any tool
// or token, over MCP, the API or Deck Link: that machine runs what it gets
// as this one (admin), so an id that reads as another route would let a
// caller do there what it may not do here.
func TestOddIDsNeverReachAnotherMachine(t *testing.T) {
	a, b, _, _, ctl := actPair(t)
	a.s.Tokens = &devices.Tokens{Path: filepath.Join(a.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	tok := map[string]string{}
	for name, sc := range map[string]access.Scope{"planner": access.Act, "chief": access.Admin, "looker": access.View} {
		secret, _, err := a.s.Tokens.Create(name, sc)
		if err != nil {
			t.Fatal(err)
		}
		tok[name] = secret
	}
	a.s.LocalAddr = "127.0.0.1:7340"
	h := a.s.LocalHandler()
	for _, id := range oddIDs {
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"send_prompt", map[string]any{"agent_id": id, "text": "made-up task", "mode": "now"}},
			{"send_prompt", map[string]any{"agent_id": id, "text": "made-up task", "mode": "queue"}},
			{"interrupt", map[string]any{"agent_id": id}},
			{"answer", map[string]any{"agent_id": id, "prompt_id": "p1", "key": "1"}},
			{"list_queue", map[string]any{"agent_id": id}},
			{"cancel_queued", map[string]any{"agent_id": id, "queue_id": "qzzzzzz"}},
			{"cancel_queued", map[string]any{"agent_id": "k3f9a2@a", "queue_id": strings.ReplaceAll(id, "k3f9a2@a", "q1")}},
			{"set_rank", map[string]any{"agent_id": id, "rank": 40.0}},
			{"set_project", map[string]any{"agent_id": id, "project": ""}},
			{"get_agent", map[string]any{"agent_id": id}},
			{"link_agents", map[string]any{"agent_id": id, "other_id": "k3f9a2@a"}},
			{"unlink_agents", map[string]any{"agent_id": "k3f9a2@a", "other_id": id}},
			{"add_session", map[string]any{"session_id": strings.ReplaceAll(id, "k3f9a2@a", "../agents/k3f9a2@a")}},
		} {
			for _, who := range []string{"planner", "chief", "looker"} {
				rpc(h, "/mcp", tok[who], call(c.tool, c.args))
			}
		}
		for _, l := range auditLines(t, b.s) {
			if strings.Contains(l.Action, "/v1/") {
				t.Fatalf("%q: attic ran %s (%d) for %s", id, l.Action, l.Status, l.Device)
			}
		}
	}
	// MCP keeps such an id here: it doesn't even try to send it.
	for _, l := range auditLines(t, a.s) {
		if strings.HasPrefix(l.Device, "mcp:") && strings.HasPrefix(l.Action, "forward ") {
			t.Errorf("%s tried to send %s (%d %s)", l.Device, l.Action, l.Status, l.Detail)
		}
	}
	// The API and Deck Link: the path as it comes, encoded.
	u := a.s.UnixHandler(nil)
	planner := devices.Device{Name: "panel", Scope: access.Act}
	for _, p := range []string{"/v1/agents/k3f9a2@a/dismiss%3F/interrupt", "/v1/agents/k3f9a2%3F@a/interrupt",
		"/v1/agents/k3f9a2%23@a/interrupt", "/v1/agents/k3f9a2@a/./interrupt", "/v1/agents/k3f9a2@a//interrupt",
		"/v1/agents/k3f9a2@a/queue/q1%2F..%2F..%2Fdismiss/cancel", "/v1/agents/k3f9a2@a/rank%3F", "/v1/agents/k3f9a2@a/",
		"/v1/agents/k3f9a2@a", "/v1/agents/k3f9a2@a/nothing", "/v1/agents/k3f9a2@a/queue//cancel"} {
		for _, method := range []string{"POST", "PUT", "GET"} {
			w := httptest.NewRecorder()
			u.ServeHTTP(w, httptest.NewRequest(method, p, strings.NewReader(`{"rank":40,"text":"x"}`)))
			asDevice(a.s, planner, method, p, []byte(`{"text":"x"}`))
		}
	}
	answers, prompts, interrupts := ctl.seen()
	if len(answers)+len(prompts)+interrupts != 0 {
		t.Errorf("attic's agent was acted on: answers %v prompts %v interrupts %d", answers, prompts, interrupts)
	}
	if _, ok := b.s.Store.Get("k3f9a2"); !ok {
		t.Error("attic's agent is gone")
	}
	for _, l := range auditLines(t, b.s) {
		if strings.Contains(l.Action, "/v1/") {
			t.Errorf("attic ran %s (%d) for %s", l.Action, l.Status, l.Device)
		}
	}
	// An act token gets the words and the one line the API gave it: the
	// path reads as an admin route.
	_, out := rpc(h, "/mcp", tok["planner"], call("interrupt", map[string]any{"agent_id": "k3f9a2@a/dismiss?"}))
	if text, isErr := toolText(t, out); !isErr || text != "mcp:planner may act, this needs admin: create a token with a wider scope in Settings, MCP" {
		t.Errorf("act token, dismiss in the id: %q", text)
	}
	lines := auditLines(t, a.s)
	if l := lines[len(lines)-1]; l.Action != "POST /v1/agents/k3f9a2@a/dismiss?/interrupt" || l.Status != 403 || l.Detail != "refused: act, needs admin" {
		t.Errorf("act token, dismiss in the id: line %+v", l)
	}
}

// A rank for another machine's agent runs the edit rule here, whatever the
// id or the path says, or isn't sent at all.
func TestRemoteRankAlwaysRunsTheEditRule(t *testing.T) {
	a, b, _, _, _ := actPair(t)
	a.s.Tokens = &devices.Tokens{Path: filepath.Join(a.dir, "mcp-tokens.json"), Files: filestore.JSON{}}
	chief, _, err := a.s.Tokens.Create("chief", access.Admin)
	if err != nil {
		t.Fatal(err)
	}
	a.s.LocalAddr = "127.0.0.1:7340"
	h := a.s.LocalHandler()
	for _, id := range []string{"k3f9a2@a", "k3f9a2@a/%72ank?", "k3f9a2@a/rank?", "k3f9a2@a/project?", "k3f9a2@a/./rank?", "k3f9a2%40a"} {
		_, out := rpc(h, "/mcp", chief, call("set_rank", map[string]any{"agent_id": id, "rank": 40.0}))
		if text, isErr := toolText(t, out); !isErr {
			t.Errorf("set_rank %q went through: %s", id, text)
		}
	}
	for _, p := range []string{"/v1/agents/k3f9a2@a/rank", "/v1/agents/k3f9a2@a/%72ank", "/v1/agents/k3f9a2@a/rank%3F", "/v1/agents/k3f9a2@a/rank/"} {
		if code, out := as(a.s, "mcp:chief", "PUT", p, `{"rank": 40}`); code < 400 {
			t.Errorf("PUT %s: %d %s", p, code, out)
		}
	}
	for _, l := range auditLines(t, b.s) {
		if strings.Contains(l.Action, "/v1/") {
			t.Errorf("attic ran %s (%d) for %s", l.Action, l.Status, l.Device)
		}
	}
}

// A call another machine can't be reached for has its forward line; the
// API's forward answers JSON.
func TestForwardLineWhenTheMachineIsAway(t *testing.T) {
	a, _, ra, rb, _ := actPair(t)
	ra.down()
	rb.down()
	waitFor(t, "attic away", 3*time.Second, func() bool { return !reachable(a, "attic") })
	w := httptest.NewRecorder()
	a.s.UnixHandler(nil).ServeHTTP(w, httptest.NewRequest("GET", "/v1/agents/k3f9a2@a/queue", nil))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Type") != "application/json" {
		t.Errorf("queue of an away agent: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	lines := auditLines(t, a.s)
	if l := lines[len(lines)-1]; l.Action != "forward GET /v1/agents/k3f9a2@a/queue" || l.Status != 503 || !strings.HasPrefix(l.Detail, "to attic: ") {
		t.Errorf("forward line: %+v", l)
	}
}

// Every call the API takes for an agent can go to another machine, and
// nothing else can. The results reads go there too, over their own route
// (resultRoutes), not as calls.
func TestAgentCallsAreTheRoutes(t *testing.T) {
	s, _ := newTestServer()
	n := 0
	for _, m := range s.Commands().Messages() {
		_, pattern, _ := strings.Cut(m.Name(), " ")
		rest, ok := strings.CutPrefix(pattern, "/v1/agents/{id}/")
		if !ok {
			continue
		}
		n++
		if resultRoutes[rest] {
			if agentCall(rest) {
				t.Errorf("%s is forwarded as a call: the results service reads it", m.Name())
			}
			continue
		}
		if !agentCall(strings.ReplaceAll(rest, "{qid}", "qzzzzzz")) {
			t.Errorf("%s doesn't go to another machine", m.Name())
		}
	}
	if n < 10 {
		t.Fatalf("only %d agent routes on the bus", n)
	}
	for _, rest := range []string{"", "/", "nothing", "rank?", "rank/", "%72ank", "queue/", "queue//cancel", "queue/../cancel",
		"queue/./cancel", "queue/a/b/cancel", "queue/q1?/cancel", "queue/q1#/cancel", "pet", "pet/hatch/x", "../dismiss", "./interrupt"} {
		if agentCall(rest) {
			t.Errorf("%q goes to another machine", rest)
		}
	}
}
