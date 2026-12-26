package golden

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// action is one /v1 write, as a web API request and (when Deck Link has the
// command) as a board's frame. setup runs on the fresh deck first; "{qid}"
// in the path is the id of the prompt it queued.
type action struct {
	name               string
	method, path, body string
	frame              func(qid string) *linkpb.Frame // nil: no Deck Link command
	setup              func(d *deck) string
}

// queueOne queues a prompt for the busy agent behind the API's back (no
// audit line, no traffic) and returns its id.
func queueOne(d *deck) string {
	it, _, err := d.srv.Queue.Add(busy, "earlier prompt", "local", false)
	if err != nil {
		panic(err)
	}
	return it.ID
}

func linkOne(d *deck) string {
	if _, err := d.srv.Links.Link(idle, busy); err != nil {
		panic(err)
	}
	return ""
}

func fr(f *linkpb.Frame) func(string) *linkpb.Frame {
	return func(string) *linkpb.Frame { return proto.Clone(f).(*linkpb.Frame) }
}

// actions: every /v1 write route, and the variants of a prompt.
var actions = []action{
	{name: "answer", method: "POST", path: "/v1/agents/" + asking + "/answer", body: `{"promptId": "p1", "key": "1"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Answer{Answer: &linkpb.Answer{AgentId: asking, PromptId: "p1", Key: "1"}}})},
	{name: "answer a stale prompt", method: "POST", path: "/v1/agents/" + asking + "/answer", body: `{"promptId": "p0", "key": "1"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Answer{Answer: &linkpb.Answer{AgentId: asking, PromptId: "p0", Key: "1"}}})},
	{name: "prompt now", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "run the tests"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: idle, Text: "run the tests"}}})},
	{name: "prompt now, busy", method: "POST", path: "/v1/agents/" + busy + "/prompt", body: `{"text": "run the tests"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: busy, Text: "run the tests"}}})},
	{name: "prompt interrupt", method: "POST", path: "/v1/agents/" + busy + "/prompt", body: `{"text": "stop and test", "mode": "interrupt"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: busy, Text: "stop and test", Mode: linkpb.SendMode_SEND_INTERRUPT}}})},
	{name: "prompt queue, idle", method: "POST", path: "/v1/agents/" + idle + "/prompt", body: `{"text": "then lint", "mode": "queue"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: idle, Text: "then lint", Mode: linkpb.SendMode_SEND_QUEUE}}})},
	{name: "prompt queue, busy, front", method: "POST", path: "/v1/agents/" + busy + "/prompt", body: `{"text": "then lint", "mode": "queue", "position": "front"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: busy, Text: "then lint", Mode: linkpb.SendMode_SEND_QUEUE, Front: true}}})},
	{name: "prompt type", method: "POST", path: "/v1/agents/" + busy + "/prompt", body: `{"text": "also docs", "mode": "type"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: busy, Text: "also docs", Mode: linkpb.SendMode_SEND_TYPE}}})},
	{name: "prompt to a session started by hand", method: "POST", path: "/v1/agents/" + byHand + "/prompt", body: `{"text": "hello"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: byHand, Text: "hello"}}})},
	{name: "cancel a queued prompt", method: "POST", path: "/v1/agents/" + busy + "/queue/{qid}/cancel", setup: queueOne,
		frame: func(qid string) *linkpb.Frame {
			return &linkpb.Frame{Body: &linkpb.Frame_Queue{Queue: &linkpb.Queue{AgentId: busy, CancelId: qid}}}
		}},
	{name: "focus", method: "POST", path: "/v1/agents/" + idle + "/focus",
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: idle}}})},
	{name: "focus an unknown agent", method: "POST", path: "/v1/agents/" + nobody + "/focus",
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: nobody}}})},
	{name: "interrupt", method: "POST", path: "/v1/agents/" + busy + "/interrupt",
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Interrupt{Interrupt: &linkpb.Interrupt{AgentId: busy}}})},
	{name: "dismiss", method: "POST", path: "/v1/agents/" + idle + "/dismiss",
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Dismiss{Dismiss: &linkpb.Dismiss{AgentId: idle}}})},
	{name: "resume", method: "POST", path: "/v1/agents/" + exited + "/resume",
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Resume{Resume: &linkpb.Resume{AgentId: exited}}})},
	{name: "move", method: "POST", path: "/v1/agents/" + idle + "/move", body: `{"slot": 12}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Move{Move: &linkpb.Move{AgentId: idle, Slot: 12}}})},
	{name: "move on the Needs you grid", method: "POST", path: "/v1/agents/" + asking + "/attention", body: `{"slot": 5}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_MoveAttention{MoveAttention: &linkpb.MoveAttention{AgentId: asking, Slot: 5}}})},
	{name: "order", method: "POST", path: "/v1/order", body: `{"ids": ["m7q2xd", "k3f9a2"]}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Order{Order: &linkpb.Order{AgentIds: []string{busy, idle}}}})},
	{name: "stash, give back", method: "POST", path: "/v1/stash", body: `{"ids": []}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Stash{Stash: &linkpb.Stash{}}})},
	{name: "magic view", method: "POST", path: "/v1/magic/view", body: `{"ids": ["k3f9a2"]}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_MagicView{MagicView: &linkpb.MagicView{AgentIds: []string{idle}}}})},
	{name: "hat for a folder", method: "POST", path: "/v1/hats", body: `{"folder": "/work/docs", "shape": "cap", "color": "teal"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SetHat{SetHat: &linkpb.SetHat{Folder: "/work/docs", Shape: "cap", Color: "teal"}}})},
	{name: "hat for an agent", method: "POST", path: "/v1/agents/" + idle + "/hat", body: `{"shape": "cap"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_SetHat{SetHat: &linkpb.SetHat{AgentId: idle, Shape: "cap"}}})},
	{name: "add a live session", method: "POST", path: "/v1/live/5e551011-aaaa-4bbb-8ccc-dddddddddddd/add", body: `{"slot": 14}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_AddLive{AddLive: &linkpb.AddLive{SessionId: "5e551011-aaaa-4bbb-8ccc-dddddddddddd", Slot: 14}}})},
	{name: "restore", method: "POST", path: "/v1/restore", body: `{}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Restore{Restore: &linkpb.Restore{}}})},
	{name: "start an agent", method: "POST", path: "/v1/agents", body: `{"folder": "/work/docs", "title": "docs"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_StartAgent{StartAgent: &linkpb.StartAgent{Folder: "/work/docs", Title: "docs"}}})},
	{name: "hatch a pet", method: "POST", path: "/v1/agents/" + idle + "/pet/hatch",
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_HatchPet{HatchPet: &linkpb.HatchPet{AgentId: idle}}})},
	{name: "handoff", method: "POST", path: "/v1/agents/" + idle + "/handoff", body: `{"account": "personal"}`,
		frame: fr(&linkpb.Frame{Body: &linkpb.Frame_Handoff{Handoff: &linkpb.Handoff{AgentId: idle, Account: "personal"}}})},
	{name: "link", method: "PUT", path: "/v1/links/" + idle + "/" + busy},
	{name: "unlink", method: "DELETE", path: "/v1/links/" + idle + "/" + busy, setup: linkOne},
	{name: "rank", method: "PUT", path: "/v1/agents/" + busy + "/rank", body: `{"rank": 40}`},
	{name: "project", method: "PUT", path: "/v1/agents/" + busy + "/project", body: `{"project": "docs"}`},
	{name: "map positions", method: "PUT", path: "/v1/map/positions", body: `{"nodes": {"k3f9a2": {"x": 240, "y": -120}}}`},
}

// covered says which of routes ("METHOD /v1/pattern") that change something
// no action (with a frame, when frames is set) makes: a new write needs an
// audit row as well as a scope row.
func covered(t *testing.T, routes []string, frames bool, what string) {
	t.Helper()
	for _, r := range routes {
		method, pattern, _ := strings.Cut(r, " ")
		if method == "GET" {
			continue
		}
		re := patternRE(pattern)
		found := false
		for _, a := range actions {
			if a.method == method && re.MatchString(a.path) && (!frames || a.frame != nil) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s %s has no row in actions (audit_test.go): add one and run -update", what, r)
		}
	}
}

// prepare runs the action's setup on d and returns its path.
func (a action) prepare(d *deck, n *ids) (path, qid string) {
	if a.setup != nil {
		qid = a.setup(d)
		if qid != "" {
			n.add(qid)
		}
	}
	return strings.ReplaceAll(a.path, "{qid}", qid), qid
}

// The audit line and the traffic of every /v1 write over HTTP: from a paired
// device on the network listener (admin), the dashboard ("web") and the
// socket ("local"); and the line a refused call leaves.
func TestAuditHTTP(t *testing.T) {
	covered(t, v1Routes(t), false, "route")
	var b strings.Builder
	b.WriteString("# each action from a paired admin device (desk-boss) on the network listener; the dashboard (web)\n" +
		"# and the socket (local) answer and write the same, with their own name, unless a line says otherwise\n")
	for _, a := range actions {
		fmt.Fprintf(&b, "== %s: %s %s %s ->", a.name, a.method, a.path, a.body)
		var first string
		for _, via := range []string{"network", "web", "local"} {
			d := newDeck(t, false)
			n := &ids{}
			path, _ := a.prepare(d, n)
			d.trail(t, n)
			var code int
			who := via
			switch via {
			case "network":
				who = deviceOf[access.Admin]
				code = d.device(who, a.method, path, a.body).Code
			case "web":
				code = d.web(a.method, path, a.body).Code
			case "local":
				code = d.local(a.method, path, a.body, nil).Code
			}
			block := fmt.Sprintf("%d\n%s", code, strings.Join(canon(d.trail(t, n), who, who), ""))
			switch {
			case first == "":
				first = block
				fmt.Fprintf(&b, " %s", block)
			case block != first:
				fmt.Fprintf(&b, "%s: %s", via, block)
			}
		}
	}
	d := newDeck(t, false)
	w := d.device(deviceOf[access.View], "POST", "/v1/agents/"+idle+"/focus", "")
	fmt.Fprintf(&b, "== refused: focus from a view device\nnetwork %d %s\n%s", w.Code, body(w.Body.Bytes()),
		strings.Join(canon(d.trail(t, &ids{}), "", ""), ""))
	check(t, "audit-http.txt", tidy(b.String()))
}

// canon writes the caller who as <caller> and the traffic's sender as
// <sender>, so the lines of two callers compare; each line ends in a newline.
func canon(lines []string, who, sender string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if who != "" {
			l = strings.ReplaceAll(l, `"device":"`+who+`"`, `"device":"<caller>"`)
			l = strings.Replace(l, "traffic "+sender+" ->", "traffic <sender> ->", 1)
		}
		out[i] = "  " + l + "\n"
	}
	return out
}

// ---- Deck Link ---------------------------------------------------------------

// board is a board on a serial line to the deck's session.
type board struct {
	t    *testing.T
	conn net.Conn
	dec  decklink.Decoder
	q    []*linkpb.Frame
	seq  uint32
	name string
}

const boardName = "oled-tile-001122"

// plugIn starts a Deck Link session for a board, approved at scope sc.
func plugIn(t *testing.T, d *deck, sc access.Scope) *board {
	t.Helper()
	b := helloOn(t, d, "")
	if w := b.next().GetWelcome(); w.GetDeviceName() != boardName {
		t.Fatalf("welcome: %+v", w)
	}
	if err := d.srv.Devices.Approve(boardName); err != nil {
		t.Fatal(err)
	}
	b.next() // welcome, approved (view)
	if sc != access.View {
		if err := d.srv.Devices.SetScope(boardName, sc); err != nil {
			t.Fatal(err)
		}
		b.next() // welcome, the new scope
	}
	return b
}

// helloOn starts a Deck Link session (on usbPort, a registered USB port,
// when it isn't "") and sends the board's Hello.
func helloOn(t *testing.T, d *deck, usbPort string) *board {
	t.Helper()
	deckEnd, boardEnd := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	s := decklink.NewSession(decklink.ServerDeck{S: d.srv}, deckEnd, "golden-port")
	s.RecheckEvery, s.Debounce = 20*time.Millisecond, 10*time.Millisecond // see approval and scope changes at once
	s.USBPort = usbPort
	done := make(chan struct{})
	go func() { _ = s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); deckEnd.Close(); boardEnd.Close(); <-done })
	b := &board{t: t, conn: boardEnd, name: boardName}
	b.send(&linkpb.Frame{Body: &linkpb.Frame_Hello{Hello: &linkpb.Hello{Protocol: 1, BoardId: "AA:BB:CC:00:11:22", Type: "oled-tile", Firmware: "1.0"}}})
	return b
}

func (b *board) send(f *linkpb.Frame) uint32 {
	b.t.Helper()
	b.seq++
	f.Seq = b.seq
	w, err := decklink.Encode(f)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := b.conn.Write(w); err != nil {
		b.t.Fatal(err)
	}
	return f.Seq
}

// next is the next frame from the deck that isn't a Ping.
func (b *board) next() *linkpb.Frame {
	b.t.Helper()
	buf := make([]byte, 4096)
	for {
		for len(b.q) > 0 {
			f := b.q[0]
			b.q = b.q[1:]
			if f.GetPing() == nil {
				return f
			}
		}
		_ = b.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := b.conn.Read(buf)
		if err != nil {
			b.t.Fatalf("waiting for a frame: %v", err)
		}
		for _, x := range b.dec.Feed(buf[:n]) {
			b.q = append(b.q, x.Frame)
		}
	}
}

// reply is the deck's answer to the frame with seq, as one line.
func (b *board) reply(seq uint32) string {
	b.t.Helper()
	for {
		f := b.next()
		if f.Seq != seq {
			continue
		}
		if r := f.GetResult(); r != nil {
			if r.Error != "" {
				return fmt.Sprintf("result %d %s", r.Code, r.Error)
			}
			return fmt.Sprintf("result %d", r.Code)
		}
		return "reply " + bodyName(f)
	}
}

// What a board gets for every /v1 write it can make over Deck Link (admin
// scope), and for a refused one (view scope). The audit lines and the
// traffic must be the network listener's (audit-http.txt), with the
// board's name.
func TestAuditDeckLink(t *testing.T) {
	covered(t, decklink.Routes(), true, "Deck Link command")
	var b strings.Builder
	for _, a := range actions {
		if a.frame == nil {
			continue
		}
		d := newDeck(t, false)
		n := &ids{}
		_, qid := a.prepare(d, n)
		bd := plugIn(t, d, access.Admin)
		d.trail(t, n)
		res := bd.reply(bd.send(a.frame(qid)))
		got := d.trail(t, n)
		fmt.Fprintf(&b, "%-36s %s\n", a.name+":", res)
		// The same action on the network listener writes the same lines.
		h := newDeck(t, false)
		hn := &ids{}
		path, _ := a.prepare(h, hn)
		h.trail(t, hn)
		h.device(deviceOf[access.Admin], a.method, path, a.body)
		want := strings.Join(h.trail(t, hn), "\n")
		if g := strings.ReplaceAll(strings.Join(got, "\n"), boardName, deviceOf[access.Admin]); g != want {
			t.Errorf("%s: Deck Link wrote\n%s\nthe network listener\n%s", a.name, g, want)
		}
	}
	d := newDeck(t, false)
	bd := plugIn(t, d, access.View)
	d.trail(t, &ids{})
	res := bd.reply(bd.send(&linkpb.Frame{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: idle}}}))
	fmt.Fprintf(&b, "%-36s %s\n%s", "refused, focus from a view board:", res, strings.Join(canon(d.trail(t, &ids{}), "", ""), ""))
	check(t, "audit-link.txt", tidy(b.String()))
}

// ---- MCP ---------------------------------------------------------------------

// mcpAction is one MCP tool call that changes something.
type mcpAction struct {
	tool  string
	args  map[string]any
	setup func(d *deck) string // "{qid}" in args is the id it returns
	fake  string               // why this answer is the fake controller's, not the daemon's
}

const fakeRestart = "the daemon would also need the agent's transcript file"

var mcpActions = []mcpAction{
	{tool: "send_prompt", args: map[string]any{"agent_id": idle, "text": "run the tests", "mode": "now"}},
	{tool: "send_prompt", args: map[string]any{"agent_id": busy, "text": "then lint"}},
	{tool: "send_prompt", args: map[string]any{"agent_id": busy, "text": "also docs", "mode": "type"}},
	{tool: "send_prompt", args: map[string]any{"agent_id": busy, "text": "stop and test", "interrupt": true}},
	{tool: "cancel_queued", args: map[string]any{"agent_id": busy, "queue_id": "{qid}"}, setup: queueOne},
	{tool: "answer", args: map[string]any{"agent_id": asking, "prompt_id": "p1", "key": "1"}},
	{tool: "interrupt", args: map[string]any{"agent_id": busy}},
	{tool: "add_session", args: map[string]any{"session_id": "5e551011-aaaa-4bbb-8ccc-dddddddddddd"}},
	{tool: "start_agent", args: map[string]any{"folder": "/work/new", "tool": "codex"}},
	{tool: "start_agent", args: map[string]any{"project": "shop"}},
	{tool: "start_agent", args: map[string]any{"folder": "/work/new", "prompt": "write the readme"}},
	{tool: "start_agent", args: map[string]any{"project": "nowhere"}},
	{tool: "restart_agent", args: map[string]any{"agent_id": idle}, fake: fakeRestart},
	{tool: "restart_agent", args: map[string]any{"agent_id": busy}},
	{tool: "restart_idle_agents", args: map[string]any{}, fake: fakeRestart},
	{tool: "restart_idle_agents", args: map[string]any{"dry_run": true}, fake: fakeRestart},
	{tool: "link_agents", args: map[string]any{"agent_id": idle, "other_id": busy}},
	{tool: "unlink_agents", args: map[string]any{"agent_id": idle, "other_id": busy}, setup: linkOne},
	{tool: "set_rank", args: map[string]any{"agent_id": busy, "rank": 40}},
	{tool: "set_project", args: map[string]any{"agent_id": busy, "project": "docs"}},
	{tool: "create_project", args: map[string]any{"name": "garden", "folders": []any{"/work/garden"}}},
	{tool: "create_project", args: map[string]any{"name": "shop", "folders": []any{"/work/shop2"}}},
	{tool: "update_project", args: map[string]any{"project": "docs", "name": "handbook"}},
	{tool: "remove_project", args: map[string]any{"project": "docs"}},
	{tool: "remove_project", args: map[string]any{"project": "nowhere"}},
}

// firstLine is a tool's answer on one line.
func firstLine(s string) string {
	var c bytes.Buffer
	if json.Compact(&c, []byte(s)) == nil {
		s = c.String()
	}
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// The audit line and the traffic of every MCP tool that changes something,
// with an admin token: over /mcp (no calling agent) and over /local/mcp as
// the agent k3f9a2 (agentctl mcp); and a call a view token can't make.
func TestAuditMCP(t *testing.T) {
	writes := map[string]bool{}
	for _, a := range mcpActions {
		writes[a.tool] = true
	}
	for _, tool := range tools(t, newDeck(t, false)) {
		if !tool.Annotations.ReadOnlyHint && !writes[tool.Name] {
			t.Errorf("tool %s changes something and has no row in mcpActions (audit_test.go): add one and run -update", tool.Name)
		}
	}
	var b strings.Builder
	b.WriteString("# each call with an admin token over /mcp (caller mcp:chief, traffic sender unknown); over /local/mcp\n" +
		"# as k3f9a2 (caller mcp:chief/k3f9a2, sender k3f9a2) it answers and writes the same unless a line says otherwise\n")
	for _, a := range mcpActions {
		if a.fake != "" {
			fmt.Fprintf(&b, "# fake: %s\n", a.fake)
		}
		fmt.Fprintf(&b, "== %s %s ->", a.tool, argsLine(a.args))
		var first string
		for _, via := range []string{"", idle} {
			d := newDeck(t, false)
			n := &ids{}
			args := map[string]any{}
			qid := ""
			if a.setup != nil {
				qid = a.setup(d)
				if qid != "" {
					n.add(qid)
				}
			}
			for k, v := range a.args {
				if v == "{qid}" {
					v = qid
				}
				args[k] = v
			}
			d.trail(t, n)
			text, isErr := d.mcp(tokenOf[access.Admin], via, a.tool, args)
			where := "/mcp"
			if via != "" {
				where = "/local/mcp as " + via
			}
			res := "ok"
			if isErr {
				res = "error"
			}
			who, sender := "mcp:chief", "unknown"
			if via != "" {
				who, sender = who+"/"+via, via
			}
			block := fmt.Sprintf("%s: %s\n%s", res, n.name(firstLine(text)), strings.Join(canon(d.trail(t, n), who, sender), ""))
			switch {
			case first == "":
				first = block
				fmt.Fprintf(&b, " %s", block)
			case block != first:
				fmt.Fprintf(&b, "%s: %s", where, block)
			}
		}
	}
	d := newDeck(t, false)
	text, _ := d.mcp(tokenOf[access.View], "", "interrupt", map[string]any{"agent_id": busy})
	fmt.Fprintf(&b, "== refused: interrupt with a view token\n/mcp: error: %s\n%s", text, strings.Join(canon(d.trail(t, &ids{}), "", ""), ""))
	check(t, "audit-mcp.txt", tidy(b.String()))
}

// argsLine is a tool's arguments in key order, on one line.
func argsLine(m map[string]any) string {
	parts := []string{}
	for _, k := range sorted(m) {
		parts = append(parts, fmt.Sprintf("%s=%v", k, m[k]))
	}
	return strings.Join(parts, " ")
}
