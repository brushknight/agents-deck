package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
)

// machineCall is one call another machine sends here, and what this machine
// answered it with when the call was replayed through the API's routes
// (before 0.8.0 moved it onto the bus): the status, the JSON body, the audit
// lines after the "asked by" line, and the traffic. A 0.7 or 0.8 peer reads
// the answer, so it stays byte for byte.
type machineCall struct {
	name         string
	scope        string // the scope of who asked there ("" : act)
	method, path string // "{qid}" in path: a prompt queued for busy
	body         string
	code         int
	out          string   // "{qid}" and "{time}" stand for the queued prompt's id and time
	audit        []string // "device|action|status|detail", after the "asked by" line
	traffic      []string // "from>to"
}

var longPrompt = `{"text": "` + strings.Repeat("a", 3*prompt.MaxBytes) + `"}`

// machineCalls covers every call the forward rule takes, with the bodies
// each route reads well and badly, and the refusals before a call runs.
// The expectations were generated on the replay (base d71e0d2d).
var machineCalls = []machineCall{
	{name: "answer", method: "POST", path: "/v1/agents/ask/answer", body: "{\"promptId\": \"p1\", \"key\": \"1\"}",
		code: 404, out: "{\"error\":\"no such agent\"}\n",
		audit: []string{"attic|POST /v1/agents/ask/answer|404|"}, traffic: nil},
	{name: "answer, a1", method: "POST", path: "/v1/agents/a1/answer", body: "{\"promptId\": \"p1\", \"key\": \"2\"}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/answer|204|"}, traffic: []string{"attic>a1"}},
	{name: "answer, not json", method: "POST", path: "/v1/agents/ask/answer", body: "nope",
		code: 400, out: "{\"error\":\"bad json\"}\n",
		audit: []string{"attic|POST /v1/agents/ask/answer|400|"}, traffic: nil},
	{name: "answer, no body", method: "POST", path: "/v1/agents/ask/answer",
		code: 400, out: "{\"error\":\"bad json\"}\n",
		audit: []string{"attic|POST /v1/agents/ask/answer|400|"}, traffic: nil},
	{name: "answer, stale prompt", method: "POST", path: "/v1/agents/a1/answer", body: "{\"promptId\": \"old\", \"key\": \"1\"}",
		code: 409, out: "{\"error\":\"prompt changed\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/answer|409|"}, traffic: nil},
	{name: "answer, unknown agent", method: "POST", path: "/v1/agents/zzz/answer", body: "{\"promptId\": \"p1\", \"key\": \"1\"}",
		code: 404, out: "{\"error\":\"no such agent\"}\n",
		audit: []string{"attic|POST /v1/agents/zzz/answer|404|"}, traffic: nil},
	{name: "prompt", method: "POST", path: "/v1/agents/a1/prompt", body: "{\"text\": \"run the tests\"}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/prompt|204|"}, traffic: []string{"attic>a1"}},
	{name: "prompt, interrupt", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"stop\", \"interrupt\": true}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/busy/prompt|204|"}, traffic: []string{"attic>busy"}},
	{name: "prompt, queue now", method: "POST", path: "/v1/agents/a1/prompt", body: "{\"text\": \"run the tests\", \"mode\": \"queue\"}",
		code: 200, out: "{\"status\":\"sent\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/prompt|200|sent now"}, traffic: []string{"attic>a1"}},
	{name: "prompt, queued", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"then the docs\", \"mode\": \"queue\"}",
		code: 202, out: "{\"id\":\"{new}\",\"position\":2,\"status\":\"queued\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/prompt|202|queued {new} at the back"}, traffic: []string{"attic>busy"}},
	{name: "prompt, queued in front", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"first\", \"mode\": \"queue\", \"position\": \"front\"}",
		code: 202, out: "{\"id\":\"{new}\",\"position\":1,\"status\":\"queued\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/prompt|202|queued {new} at the front"}, traffic: []string{"attic>busy"}},
	{name: "prompt, type", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"and the docs\", \"mode\": \"type\"}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/busy/prompt|204|"}, traffic: []string{"attic>busy"}},
	{name: "prompt, busy", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"go\", \"mode\": \"now\"}",
		code: 409, out: "{\"error\":\"the agent is working on a turn: wait until it is idle, or send with interrupt to stop it first\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/prompt|409|"}, traffic: nil},
	{name: "prompt, not ours", method: "POST", path: "/v1/agents/ext/prompt", body: "{\"text\": \"go\", \"mode\": \"queue\"}",
		code: 422, out: "{\"error\":\"the deck can't type into this session: this session runs in another terminal\"}\n",
		audit: []string{"attic|POST /v1/agents/ext/prompt|422|"}, traffic: nil},
	{name: "prompt, unknown agent", method: "POST", path: "/v1/agents/zzz/prompt", body: "{\"text\": \"go\"}",
		code: 404, out: "{\"error\":\"no such agent\"}\n",
		audit: []string{"attic|POST /v1/agents/zzz/prompt|404|"}, traffic: nil},
	{name: "prompt, bad mode", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"go\", \"mode\": \"later\"}",
		code: 400, out: "{\"error\":\"\\\"mode\\\" is now, interrupt, queue or type\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/prompt|400|"}, traffic: nil},
	{name: "prompt, interrupt and queue", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"go\", \"mode\": \"queue\", \"interrupt\": true}",
		code: 400, out: "{\"error\":\"\\\"interrupt\\\": true goes with \\\"mode\\\": \\\"interrupt\\\" only\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/prompt|400|"}, traffic: nil},
	{name: "prompt, bad position", method: "POST", path: "/v1/agents/busy/prompt", body: "{\"text\": \"go\", \"mode\": \"queue\", \"position\": \"middle\"}",
		code: 400, out: "{\"error\":\"\\\"position\\\" is back or front\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/prompt|400|"}, traffic: nil},
	{name: "prompt, empty text", method: "POST", path: "/v1/agents/a1/prompt", body: "{\"text\": \"  \"}",
		code: 400, out: "{\"error\":\"the prompt is empty\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/prompt|400|"}, traffic: nil},
	{name: "prompt, not json", method: "POST", path: "/v1/agents/a1/prompt", body: "{\"text\":",
		code: 400, out: "{\"error\":\"body must be {\\\"text\\\": \\\"...\\\", \\\"mode\\\": \\\"now\\\"|\\\"interrupt\\\"|\\\"queue\\\"|\\\"type\\\"}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/prompt|400|"}, traffic: nil},
	{name: "prompt, too long", method: "POST", path: "/v1/agents/a1/prompt", body: longPrompt,
		code: 400, out: "{\"error\":\"body must be {\\\"text\\\": \\\"...\\\", \\\"mode\\\": \\\"now\\\"|\\\"interrupt\\\"|\\\"queue\\\"|\\\"type\\\"}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/prompt|400|"}, traffic: nil},
	{name: "queue", method: "GET", path: "/v1/agents/busy/queue",
		code: 200, out: "{\"queue\":[{\"id\":\"{qid}\",\"text\":\"first\",\"by\":\"web\",\"queuedAt\":\"{time}\"}]}\n",
		audit: nil, traffic: nil},
	{name: "queue, unknown agent", method: "GET", path: "/v1/agents/zzz/queue",
		code: 404, out: "{\"error\":\"no such agent\"}\n",
		audit: nil, traffic: nil},
	{name: "queue, viewer", scope: "view", method: "GET", path: "/v1/agents/busy/queue",
		code: 200, out: "{\"queue\":[{\"id\":\"{qid}\",\"text\":\"first\",\"by\":\"web\",\"queuedAt\":\"{time}\"}]}\n",
		audit: nil, traffic: nil},
	{name: "queue cancel", method: "POST", path: "/v1/agents/busy/queue/{qid}/cancel",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/busy/queue/{qid}/cancel|204|cancelled {qid}"}, traffic: []string{"attic>busy"}},
	{name: "queue cancel, none", method: "POST", path: "/v1/agents/busy/queue/qnone/cancel",
		code: 404, out: "{\"error\":\"no such queued prompt: it was sent or cancelled already\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/queue/qnone/cancel|404|"}, traffic: nil},
	{name: "focus", method: "POST", path: "/v1/agents/a1/focus",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/focus|204|"}, traffic: nil},
	{name: "focus, unknown agent", method: "POST", path: "/v1/agents/zzz/focus",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/zzz/focus|204|"}, traffic: nil},
	{name: "interrupt", method: "POST", path: "/v1/agents/busy/interrupt",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/busy/interrupt|204|"}, traffic: []string{"attic>busy"}},
	{name: "interrupt, unknown agent", method: "POST", path: "/v1/agents/zzz/interrupt",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/zzz/interrupt|204|"}, traffic: []string{"attic>zzz"}},
	{name: "dismiss, as act", method: "POST", path: "/v1/agents/a1/dismiss",
		code: 403, out: "{\"error\":\"panel@attic may act, this needs admin\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/dismiss|403|refused: act, needs admin"}, traffic: nil},
	{name: "dismiss", scope: "admin", method: "POST", path: "/v1/agents/a1/dismiss",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/dismiss|204|"}, traffic: nil},
	{name: "move", method: "POST", path: "/v1/agents/a1/move", body: "{\"slot\": 3}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/move|204|"}, traffic: nil},
	{name: "move, out of range", method: "POST", path: "/v1/agents/a1/move", body: "{\"slot\": 999}",
		code: 400, out: "{\"error\":\"body must be {\\\"slot\\\": 0..255}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/move|400|"}, traffic: nil},
	{name: "move, no slot", method: "POST", path: "/v1/agents/a1/move", body: "{}",
		code: 400, out: "{\"error\":\"body must be {\\\"slot\\\": 0..255}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/move|400|"}, traffic: nil},
	{name: "attention", method: "POST", path: "/v1/agents/ask/attention", body: "{\"slot\": 2}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/ask/attention|204|"}, traffic: nil},
	{name: "attention, doesn't need you", method: "POST", path: "/v1/agents/a1/attention", body: "{\"slot\": 2}",
		code: 409, out: "{\"error\":\"the agent isn't on the Needs you screen\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/attention|409|"}, traffic: nil},
	{name: "attention, out of range", method: "POST", path: "/v1/agents/ask/attention", body: "{\"slot\": 0}",
		code: 400, out: "{\"error\":\"body must be {\\\"slot\\\": 1..16}\"}\n",
		audit: []string{"attic|POST /v1/agents/ask/attention|400|"}, traffic: nil},
	{name: "hat", method: "POST", path: "/v1/agents/a1/hat", body: "{\"shape\": \"cap\"}",
		code: 400, out: "{\"error\":\"this agent has no working folder\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/hat|400|"}, traffic: nil},
	{name: "hat, not json", method: "POST", path: "/v1/agents/a1/hat", body: "cap",
		code: 400, out: "{\"error\":\"body must be {\\\"shape\\\", \\\"color\\\"} or {\\\"auto\\\": true}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/hat|400|"}, traffic: nil},
	{name: "resume", scope: "admin", method: "POST", path: "/v1/agents/a1/resume",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/resume|204|"}, traffic: nil},
	{name: "pet hatch", method: "POST", path: "/v1/agents/a1/pet/hatch",
		code: 409, out: "{\"error\":\"Agent pets is off\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/pet/hatch|409|"}, traffic: nil},
	{name: "handoff", scope: "admin", method: "POST", path: "/v1/agents/a1/handoff", body: "{\"account\": \"work\"}",
		code: 501, out: "{\"error\":\"handing over is not available\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/handoff|501|"}, traffic: nil},
	{name: "handoff, no account", scope: "admin", method: "POST", path: "/v1/agents/a1/handoff", body: "{}",
		code: 400, out: "{\"error\":\"body must be {\\\"account\\\": \\\"\\u003cname\\u003e\\\"}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/handoff|400|"}, traffic: nil},
	{name: "rank", scope: "admin", method: "PUT", path: "/v1/agents/a1/rank", body: "{\"rank\": 60}",
		code: 204, out: "",
		audit: []string{"attic|PUT /v1/agents/a1/rank|204|"}, traffic: nil},
	{name: "rank, out of range", scope: "admin", method: "PUT", path: "/v1/agents/a1/rank", body: "{\"rank\": 101}",
		code: 400, out: "{\"error\":\"a rank is 0 to 100\"}\n",
		audit: []string{"attic|PUT /v1/agents/a1/rank|400|"}, traffic: nil},
	{name: "rank, no rank", scope: "admin", method: "PUT", path: "/v1/agents/a1/rank", body: "{}",
		code: 400, out: "{\"error\":\"body must be {\\\"rank\\\": \\u003c0 to 100\\u003e}\"}\n",
		audit: []string{"attic|PUT /v1/agents/a1/rank|400|"}, traffic: nil},
	{name: "rank, unknown agent", scope: "admin", method: "PUT", path: "/v1/agents/zzz/rank", body: "{\"rank\": 60}",
		code: 404, out: "{\"error\":\"no agent zzz\"}\n",
		audit: []string{"attic|PUT /v1/agents/zzz/rank|404|"}, traffic: nil},
	{name: "project", scope: "admin", method: "PUT", path: "/v1/agents/a1/project", body: "{\"project\": null}",
		code: 204, out: "",
		audit: []string{"attic|PUT /v1/agents/a1/project|204|"}, traffic: nil},
	{name: "project, none", scope: "admin", method: "PUT", path: "/v1/agents/a1/project", body: "{\"project\": \"\"}",
		code: 204, out: "",
		audit: []string{"attic|PUT /v1/agents/a1/project|204|"}, traffic: nil},
	{name: "project, unknown", scope: "admin", method: "PUT", path: "/v1/agents/a1/project", body: "{\"project\": \"garden\"}",
		code: 400, out: "{\"error\":\"no project garden\"}\n",
		audit: []string{"attic|PUT /v1/agents/a1/project|400|"}, traffic: nil},
	{name: "project, no project", scope: "admin", method: "PUT", path: "/v1/agents/a1/project", body: "{}",
		code: 400, out: "{\"error\":\"body must be {\\\"project\\\": \\\"\\u003cproject id or name\\u003e\\\"}, {\\\"project\\\": \\\"\\\"} for none, or {\\\"project\\\": null} for the project of its folder\"}\n",
		audit: []string{"attic|PUT /v1/agents/a1/project|400|"}, traffic: nil},
	{name: "a viewer interrupts", scope: "view", method: "POST", path: "/v1/agents/busy/interrupt",
		code: 403, out: "{\"error\":\"panel@attic may view, this needs act\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/interrupt|403|refused: view, needs act"}, traffic: nil},
	{name: "a viewer ranks", scope: "view", method: "PUT", path: "/v1/agents/a1/rank", body: "{\"rank\": 60}",
		code: 403, out: "{\"error\":\"panel@attic may view, this needs admin\"}\n",
		audit: []string{"attic|PUT /v1/agents/a1/rank|403|refused: view, needs admin"}, traffic: nil},
	{name: "no such scope", scope: "root", method: "POST", path: "/v1/agents/busy/interrupt",
		code: 400, out: "{\"error\":\"bad scope\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/interrupt|400|not run: no such scope"}, traffic: nil},
	{name: "a route that isn't an agent call", method: "POST", path: "/v1/order",
		code: 400, out: "{\"error\":\"bad path\"}\n",
		audit: []string{"attic|POST /v1/order|400|not run: not a call for an agent"}, traffic: nil},
	{name: "a call that isn't one", method: "POST", path: "/v1/agents/a1/wipe",
		code: 400, out: "{\"error\":\"bad path\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/wipe|400|not run: not a call for an agent"}, traffic: nil},
	{name: "the wrong method", method: "GET", path: "/v1/agents/a1/interrupt",
		code: 400, out: "{\"error\":\"bad path\"}\n",
		audit: []string{"attic|GET /v1/agents/a1/interrupt|400|not run: not a call for an agent"}, traffic: nil},
	{name: "a queue post", method: "POST", path: "/v1/agents/a1/queue",
		code: 400, out: "{\"error\":\"bad path\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/queue|400|not run: not a call for an agent"}, traffic: nil},
	{name: "another machine's agent", method: "POST", path: "/v1/agents/a1@b/interrupt",
		code: 400, out: "{\"error\":\"bad path\"}\n",
		audit: []string{"attic|POST /v1/agents/a1@b/interrupt|400|not run: not a call for an agent"}, traffic: nil},
	{name: "a query", method: "POST", path: "/v1/agents/a1/interrupt?x=1",
		code: 400, out: "{\"error\":\"bad path\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/interrupt?x=1|400|not run: not a call for an agent"}, traffic: nil},
}

// runMachineCall runs c on a fresh deck (newQueueServer: a1 idle, busy
// running with one prompt queued, ask waiting on p1, ext not ours) as a
// call from attic, which holds admin, and gives what it answered.
func runMachineCall(t *testing.T, c machineCall) (code int, out string, audit, pulses []string) {
	t.Helper()
	s, _, _ := newQueueServer(t, "")
	s.Traffic = traffic.New(time.Now)
	it, _, err := s.Queue.Add("busy", "first", "web", false)
	if err != nil {
		t.Fatal(err)
	}
	scope := c.scope
	if scope == "" {
		scope = "act"
	}
	attic := devices.Device{Name: "attic", Kind: devices.Node, Scope: devices.NodeJoinScope}
	path := strings.ReplaceAll(c.path, "{qid}", it.ID)
	code, raw := s.runFromMachine(attic, machines.Call{Key: "c1", By: "panel@attic", Scope: scope, Method: c.method, Path: path, Body: []byte(c.body)})
	norm := func(x string) string {
		x = strings.ReplaceAll(x, it.ID, "{qid}")
		x = queuedRe.ReplaceAllString(x, "{new}")
		return timeRe.ReplaceAllString(x, `"{time}"`)
	}
	out = norm(string(raw))
	lines := auditLines(t, s)
	if len(lines) == 0 || lines[0].Detail != "from attic, asked by panel@attic, key c1" || lines[0].Action != c.method+" "+path ||
		lines[0].Device != "attic" || lines[0].Status != 0 {
		t.Errorf("%s: the first line isn't who asked: %+v", c.name, lines)
	} else {
		lines = lines[1:]
	}
	for _, l := range lines {
		audit = append(audit, norm(fmt.Sprintf("%s|%s|%d|%s", l.Device, l.Action, l.Status, l.Detail)))
	}
	for _, p := range s.Traffic.Pairs() {
		pulses = append(pulses, p.From+">"+p.To)
	}
	return code, out, audit, pulses
}

var queuedRe = regexp.MustCompile(`\bq[0-9a-z]{6}\b`)

var timeRe = regexp.MustCompile(`"\d{4}-\d\d-\d\dT[^"]+"`)

// A call another machine sends answers as it did when it was replayed
// through the API: for every call the forward rule takes, good and bad
// bodies, refusals and unknown paths, the same status, body, audit lines
// and traffic.
func TestMachineCallsAnswerAsTheReplay(t *testing.T) {
	dump := os.Getenv("MACHINE_CALLS_DUMP") != ""
	for _, c := range machineCalls {
		code, out, audit, pulses := runMachineCall(t, c)
		if dump {
			fmt.Printf("\t{name: %q, scope: %q, method: %q, path: %q, body: %q,\n\t\tcode: %d, out: %q,\n\t\taudit: %#v, traffic: %#v},\n",
				c.name, c.scope, c.method, c.path, c.body, code, out, audit, pulses)
			continue
		}
		if code != c.code || out != c.out {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, out, c.code, c.out)
		}
		if strings.Join(audit, "\n") != strings.Join(c.audit, "\n") {
			t.Errorf("%s: audit\n%s\nwant\n%s", c.name, strings.Join(audit, "\n"), strings.Join(c.audit, "\n"))
		}
		if strings.Join(pulses, " ") != strings.Join(c.traffic, " ") {
			t.Errorf("%s: traffic %q, want %q", c.name, pulses, c.traffic)
		}
	}
}

// heldCalls are calls for an agent another action holds: each gives up
// after dispatchWait, answers busy and never runs later. Focus doesn't wait.
var heldCalls = []machineCall{
	{name: "interrupt", method: "POST", path: "/v1/agents/busy/interrupt",
		code: 409, out: "{\"error\":\"the agent is busy with another action: try again in a moment (context deadline exceeded)\"}\n",
		audit: []string{"attic|POST /v1/agents/busy/interrupt|409|"}, traffic: nil},
	{name: "prompt", method: "POST", path: "/v1/agents/a1/prompt", body: "{\"text\": \"run the tests\"}",
		code: 409, out: "{\"error\":\"the agent is busy with another action: try again in a moment (context deadline exceeded)\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/prompt|409|"}, traffic: nil},
	{name: "prompt, queue", method: "POST", path: "/v1/agents/a1/prompt", body: "{\"text\": \"run the tests\", \"mode\": \"queue\"}",
		code: 409, out: "{\"error\":\"the agent is busy with another action: try again in a moment (context deadline exceeded)\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/prompt|409|"}, traffic: nil},
	{name: "answer", method: "POST", path: "/v1/agents/a1/answer", body: "{\"promptId\": \"p1\", \"key\": \"2\"}",
		code: 409, out: "{\"error\":\"the agent is busy with another action: try again in a moment (context deadline exceeded)\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/answer|409|"}, traffic: nil},
	{name: "move", method: "POST", path: "/v1/agents/a1/move", body: "{\"slot\": 3}",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/move|204|"}, traffic: nil},
	{name: "rank", scope: "admin", method: "PUT", path: "/v1/agents/a1/rank", body: "{\"rank\": 60}",
		code: 204, out: "",
		audit: []string{"attic|PUT /v1/agents/a1/rank|204|"}, traffic: nil},
	{name: "dismiss", scope: "admin", method: "POST", path: "/v1/agents/a1/dismiss",
		code: 409, out: "{\"error\":\"the agent is busy with another action: try again in a moment (context deadline exceeded)\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/dismiss|409|"}, traffic: nil},
	{name: "focus", method: "POST", path: "/v1/agents/a1/focus",
		code: 204, out: "",
		audit: []string{"attic|POST /v1/agents/a1/focus|204|"}, traffic: nil},
	{name: "move, bad body", method: "POST", path: "/v1/agents/a1/move", body: "{\"slot\": 999}",
		code: 400, out: "{\"error\":\"body must be {\\\"slot\\\": 0..255}\"}\n",
		audit: []string{"attic|POST /v1/agents/a1/move|400|"}, traffic: nil},
}

func TestMachineCallsGiveUpOnAHeldAgent(t *testing.T) {
	defer func(d time.Duration) { dispatchWait = d }(dispatchWait)
	dispatchWait = 50 * time.Millisecond
	dump := os.Getenv("MACHINE_CALLS_DUMP") != ""
	for _, c := range heldCalls {
		s, ctl, _ := newQueueServer(t, "")
		s.Traffic = traffic.New(time.Now)
		attic := devices.Device{Name: "attic", Kind: devices.Node, Scope: devices.NodeJoinScope}
		id := strings.Split(c.path, "/")[3]
		release := s.Commands().Locks().Lock(id)
		scope := c.scope
		if scope == "" {
			scope = "act"
		}
		type answer struct {
			code int
			out  []byte
		}
		got := make(chan answer, 1)
		go func() {
			code, out := s.runFromMachine(attic, machines.Call{Key: "c1", By: "panel@attic", Scope: scope, Method: c.method, Path: c.path, Body: []byte(c.body)})
			got <- answer{code, out}
		}()
		var a answer
		select {
		case a = <-got:
		case <-time.After(5 * time.Second):
			release()
			t.Fatalf("%s: waited with no end for a held agent", c.name)
		}
		release()
		time.Sleep(20 * time.Millisecond)
		var audit, pulses []string
		for _, l := range auditLines(t, s)[1:] {
			audit = append(audit, fmt.Sprintf("%s|%s|%d|%s", l.Device, l.Action, l.Status, l.Detail))
		}
		for _, p := range s.Traffic.Pairs() {
			pulses = append(pulses, p.From+">"+p.To)
		}
		if dump {
			fmt.Printf("\t{name: %q, scope: %q, method: %q, path: %q, body: %q,\n\t\tcode: %d, out: %q,\n\t\taudit: %#v, traffic: %#v},\n",
				c.name, c.scope, c.method, c.path, c.body, a.code, string(a.out), audit, pulses)
			continue
		}
		if a.code != c.code || string(a.out) != c.out {
			t.Errorf("%s: %d %q, want %d %q", c.name, a.code, a.out, c.code, c.out)
		}
		if strings.Join(audit, "\n") != strings.Join(c.audit, "\n") {
			t.Errorf("%s: audit\n%s\nwant\n%s", c.name, strings.Join(audit, "\n"), strings.Join(c.audit, "\n"))
		}
		if strings.Join(pulses, " ") != strings.Join(c.traffic, " ") {
			t.Errorf("%s: traffic %q, want %q", c.name, pulses, c.traffic)
		}
		if c.code == http.StatusConflict && (len(ctl.prompted) != 0) {
			t.Errorf("%s: typed after it was refused: %q", c.name, ctl.prompted)
		}
	}
}

// localOnlyCall is a command for an agent that works on this computer only,
// named like a call the forward rule takes (no such command is on the
// deck's bus today).
type localOnlyCall struct {
	AgentID string
	Caller  access.Caller
}

func (localOnlyCall) Name() string            { return "POST /v1/agents/{id}/" + "queue" }
func (localOnlyCall) Need() access.Scope      { return access.View }
func (localOnlyCall) Surface() access.Surface { return access.Local }
func (c localOnlyCall) By() access.Caller     { return c.Caller }
func (c localOnlyCall) Agent() string         { return c.AgentID }

// A call another machine sends for a command that works on this computer
// only is refused before it runs, with its refusal line, whatever scope
// who asked holds.
func TestMachineCallRefusedForALocalOnlyCommand(t *testing.T) {
	s, _, _ := newQueueServer(t, "")
	ran := false
	bus.Register(s.Commands(), func(context.Context, localOnlyCall) (agentsvc.Done, error) { ran = true; return agentsvc.Done{}, nil })
	attic := devices.Device{Name: "attic", Kind: devices.Node, Scope: devices.NodeJoinScope}
	code, out := s.runFromMachine(attic, machines.Call{Key: "c1", By: "panel@attic", Scope: "admin", Method: "POST", Path: "/v1/agents/a1/queue"})
	if code != http.StatusForbidden || string(out) != "{\"error\":\"this works on this computer only\"}\n" || ran {
		t.Errorf("%d %q, ran %v", code, out, ran)
	}
	lines := auditLines(t, s)
	if len(lines) != 2 || lines[1].Device != "attic" || lines[1].Action != "POST /v1/agents/a1/queue" || lines[1].Status != http.StatusForbidden ||
		lines[1].Detail != "refused: on this computer only" {
		t.Errorf("audit: %+v", lines)
	}
}

// Every call for an agent on the bus has its handler, under the bus's
// name, and there is no handler for a call the bus doesn't have: a call
// another machine sends finds the command the machine service named.
func TestEveryAgentCallHasItsHandler(t *testing.T) {
	s, _ := newTestServer()
	onBus := map[string]bool{}
	for _, m := range s.Commands().Messages() {
		method, pattern, _ := strings.Cut(m.Name(), " ")
		if resultRoutes[strings.TrimPrefix(pattern, "/v1/agents/{id}/")] {
			continue // read by the results service, never run as another machine's call
		}
		if strings.HasPrefix(pattern, "/v1/agents/{id}/") || machinerule.DeckCall(method, pattern) {
			onBus[m.Name()] = true
			if httpserver.AgentCalls[m.Name()] == nil {
				t.Errorf("%s has no handler", m.Name())
			}
		}
	}
	for name := range httpserver.AgentCalls {
		if !onBus[name] {
			t.Errorf("%s has a handler but no command on the bus", name)
		}
	}
	if len(onBus) < 15 {
		t.Fatalf("only %d agent calls on the bus", len(onBus))
	}
}

// A call another machine sends marks the machine seen once it ran, never
// when it was refused.
func TestMachineCallMarksTheMachineSeen(t *testing.T) {
	s, _ := newTestServer()
	boss, _ := s.Devices.Get("boss")
	if !boss.LastSeen.IsZero() {
		t.Fatalf("seen before any call: %v", boss.LastSeen)
	}
	call := machines.Call{Key: "c1", By: "panel@boss", Scope: "view", Method: "POST", Path: "/v1/agents/a1/interrupt"}
	if code, _ := s.runFromMachine(boss, call); code != http.StatusForbidden {
		t.Fatalf("a viewer's interrupt: %d", code)
	}
	if d, _ := s.Devices.Get("boss"); !d.LastSeen.IsZero() {
		t.Errorf("seen after a refused call: %v", d.LastSeen)
	}
	call.Scope, call.Key = "act", "c2"
	if code, out := s.runFromMachine(boss, call); code != http.StatusNoContent {
		t.Fatalf("interrupt: %d %s", code, out)
	}
	if d, _ := s.Devices.Get("boss"); d.LastSeen.IsZero() {
		t.Error("not seen after a call that ran")
	}
}
