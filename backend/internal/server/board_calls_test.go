package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentanswer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentattention"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentdismiss"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentfocus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandoff"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentinterrupt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentmove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentresume"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/deckorder"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/magicview"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/pethatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionsrestore"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/stashtake"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/deckstate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/hatlist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/linklist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/sessionlist"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// boardCall is one board command: the message and body Deck Link builds
// from its frame, and the request a board's frame was before (replayed
// through the API, asDevice): the method, the path with its ids escaped, the body.
type boardCall struct {
	m            bus.Message
	body         any
	method, path string
}

func (c boardCall) raw() []byte {
	if c.body == nil {
		return nil
	}
	b, _ := json.Marshal(c.body)
	return b
}

// boardCalls is every command a board sends, for agent id (a queue or
// session id where it takes one), with bodies at and past each route's
// limits.
func boardCalls(by access.Caller, id string) []boardCall {
	agent := func(call string) string { return "/v1/agents/" + url.PathEscape(id) + "/" + call }
	return []boardCall{
		{agentanswer.AgentAnswerCommand{AgentID: id, PromptID: "p1", Key: "1", Caller: by}, map[string]string{"promptId": "p1", "key": "1"}, "POST", agent("answer")},
		{agentanswer.AgentAnswerCommand{AgentID: id, PromptID: "p1", Key: strings.Repeat("<", 700), Caller: by},
			map[string]string{"promptId": "p1", "key": strings.Repeat("<", 700)}, "POST", agent("answer")},
		// {"key":"…","promptId":"p1"} at 4096 bytes, the route's limit, and one past it.
		{agentanswer.AgentAnswerCommand{AgentID: id, PromptID: "p1", Key: strings.Repeat("x", 4070), Caller: by},
			map[string]string{"promptId": "p1", "key": strings.Repeat("x", 4070)}, "POST", agent("answer")},
		{agentanswer.AgentAnswerCommand{AgentID: id, PromptID: "p1", Key: strings.Repeat("x", 4071), Caller: by},
			map[string]string{"promptId": "p1", "key": strings.Repeat("x", 4071)}, "POST", agent("answer")},
		{agentfocus.AgentFocusCommand{AgentID: id, Caller: by}, nil, "POST", agent("focus")},
		{agentinterrupt.AgentInterruptCommand{AgentID: id, Caller: by}, nil, "POST", agent("interrupt")},
		{agentdismiss.AgentDismissCommand{AgentID: id, Caller: by}, nil, "POST", agent("dismiss")},
		{agentresume.AgentResumeCommand{AgentID: id, Caller: by}, nil, "POST", agent("resume")},
		{pethatch.PetHatchCommand{AgentID: id, Caller: by}, nil, "POST", agent("pet/hatch")},
		{agenthandoff.AgentHandoffCommand{AgentID: id, Account: "work", Caller: by}, map[string]string{"account": "work"}, "POST", agent("handoff")},
		{agenthandoff.AgentHandoffCommand{AgentID: id, Caller: by}, map[string]string{"account": ""}, "POST", agent("handoff")},
		{agentmove.AgentMoveCommand{AgentID: id, Slot: 3, Caller: by}, map[string]int{"slot": 3}, "POST", agent("move")},
		{agentmove.AgentMoveCommand{AgentID: id, Slot: 256, Caller: by}, map[string]int{"slot": 256}, "POST", agent("move")},
		{agentattention.AgentAttentionCommand{AgentID: id, Spot: 17, Caller: by}, map[string]int{"slot": 17}, "POST", agent("attention")},
		{agentprompt.AgentPromptCommand{AgentID: id, Text: "fix it", Caller: by}, map[string]any{"text": "fix it", "interrupt": false}, "POST", agent("prompt")},
		{agentprompt.AgentPromptCommand{AgentID: id, Text: "fix it", Caller: by}, map[string]any{"text": "fix it", "interrupt": true}, "POST", agent("prompt")},
		{agentprompt.AgentPromptCommand{AgentID: id, Text: "later", Mode: prompt.Queue, Front: true, Caller: by},
			map[string]any{"text": "later", "interrupt": true, "mode": "queue", "position": "front"}, "POST", agent("prompt")},
		{agentprompt.AgentPromptCommand{AgentID: id, Text: strings.Repeat("<", 2001), Caller: by},
			map[string]any{"text": strings.Repeat("<", 2001), "interrupt": false}, "POST", agent("prompt")},
		{agentprompt.AgentPromptCommand{AgentID: id, Text: "", Mode: prompt.Type, Caller: by}, map[string]any{"text": "", "interrupt": false, "mode": "type"}, "POST", agent("prompt")},
		{queuelist.QueueListQuery{AgentID: id, Caller: by}, nil, "GET", agent("queue")},
		{queuecancel.QueueCancelCommand{AgentID: "a1", QueueID: id, Caller: by}, nil, "POST", "/v1/agents/a1/queue/" + url.PathEscape(id) + "/cancel"},
		{queuecancel.QueueCancelCommand{AgentID: id, QueueID: "q1", Caller: by}, nil, "POST", agent("queue/q1/cancel")},
		{hatset.AgentHatSetCommand{AgentID: id, Shape: "cap", Caller: by}, map[string]any{"shape": "cap", "color": "", "auto": false}, "POST", agent("hat")},
		{sessionadd.SessionAddCommand{SessionID: id, Slot: -1, Caller: by}, nil, "POST", "/v1/live/" + url.PathEscape(id) + "/add"},
		{sessionadd.SessionAddCommand{SessionID: id, Slot: -1, Caller: by}, map[string]int{"slot": 999}, "POST", "/v1/live/" + url.PathEscape(id) + "/add"},
		{sessionadd.SessionAddCommand{SessionID: id, Slot: 0, Caller: by}, map[string]int{"slot": 0}, "POST", "/v1/live/" + url.PathEscape(id) + "/add"},
		{sessionadd.SessionAddCommand{SessionID: id, Slot: 255, Caller: by}, map[string]int{"slot": 255}, "POST", "/v1/live/" + url.PathEscape(id) + "/add"},
		{sessionadd.SessionAddCommand{SessionID: id, Slot: 256, Caller: by}, map[string]int{"slot": 256}, "POST", "/v1/live/" + url.PathEscape(id) + "/add"},
	}
}

// deckCalls are the board commands that name no agent in their path.
func deckCalls(by access.Caller) []boardCall {
	many := strings.Split(strings.Repeat("a1,", 17)+"b2", ",")
	huge := strings.Split(strings.Repeat("<,", 2000)+"x", ",")
	return []boardCall{
		{deckstate.DeckStateQuery{Caller: by}, nil, "GET", "/v1/state"},
		{hatlist.HatListQuery{Caller: by}, nil, "GET", "/v1/hats"},
		{sessionlist.SessionListQuery{Caller: by}, nil, "GET", "/v1/live"},
		{linklist.LinkListQuery{Caller: by}, nil, "GET", "/v1/links"},
		{deckorder.DeckOrderCommand{IDs: []string{"a1"}, Caller: by}, map[string][]string{"ids": {"a1"}}, "POST", "/v1/order"},
		{deckorder.DeckOrderCommand{Caller: by}, map[string][]string{"ids": nil}, "POST", "/v1/order"},
		{deckorder.DeckOrderCommand{IDs: huge, Caller: by}, map[string][]string{"ids": huge}, "POST", "/v1/order"},
		{stashtake.StashTakeCommand{IDs: []string{}, Caller: by}, map[string]any{"ids": []string{}, "all": false}, "POST", "/v1/stash"},
		{stashtake.StashTakeCommand{IDs: many, Caller: by}, map[string]any{"ids": many, "all": false}, "POST", "/v1/stash"},
		{magicview.MagicViewCommand{IDs: many, Caller: by}, map[string][]string{"ids": many}, "POST", "/v1/magic/view"},
		{magicview.MagicViewCommand{IDs: huge, Caller: by}, map[string][]string{"ids": huge}, "POST", "/v1/magic/view"},
		{hatset.HatSetCommand{Folder: "/work/shop", Shape: "cap", Caller: by}, map[string]any{"folder": "/work/shop", "shape": "cap", "color": "", "auto": false}, "POST", "/v1/hats"},
		{hatset.HatSetCommand{Caller: by}, map[string]any{"folder": "", "shape": "", "color": "", "auto": false}, "POST", "/v1/hats"},
		{sessionsrestore.SessionsRestoreCommand{Caller: by}, nil, "POST", "/v1/restore"},
		{sessionsrestore.SessionsRestoreCommand{IDs: huge, Caller: by}, map[string][]string{"ids": huge}, "POST", "/v1/restore"},
	}
}

// boardOddIDs are ids no deck makes, beside real ones.
var boardOddIDs = []string{"a1", "/", "//", "a1//dismiss", "zz9", "", ".", "..", "a1/dismiss", "a1/dismiss?", "a1?", "a1#x", "a%2Fb", "a%zz", "a1/",
	"dismiss", "x/../dismiss", "./a1", "A1", "a 1", "ü", strings.Repeat("a", 41), "q/x", "a1;x"}

type boardCtl struct {
	mu    sync.Mutex
	calls []string
}

func (c *boardCtl) rec(s string) error {
	c.mu.Lock()
	c.calls = append(c.calls, s)
	c.mu.Unlock()
	return nil
}
func (c *boardCtl) Answer(id, p, k string) error { return c.rec("answer " + id + " " + p + " " + k) }
func (c *boardCtl) Focus(id string) error        { return c.rec("focus " + id) }
func (c *boardCtl) Interrupt(id string) error    { return c.rec("interrupt " + id) }
func (c *boardCtl) Dismiss(id string) error      { return c.rec("dismiss " + id) }
func (c *boardCtl) Resume(id string) error       { return c.rec("resume " + id) }
func (c *boardCtl) LiveJSON() any                { return []any{} }
func (c *boardCtl) AddLive(id string, slot int) error {
	return c.rec(fmt.Sprintf("add %s in slot %d", id, slot))
}
func (c *boardCtl) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.calls
	c.calls = nil
	return out
}

// A board's command on the bus answers, audits and runs as its request did
// when it was replayed through the API (asDevice), for every command, with ids the deck makes and ids it
// doesn't, bodies past each route's limits, and each scope: the status, the
// body, every audit line and what the controller was asked to do.
func TestBoardCallAnswersAsDispatch(t *testing.T) {
	for _, name := range []string{"viewer", "panel", "boss"} {
		bus1, ctl1 := newTestServer()
		was, ctl2 := newTestServer()
		c1, c2 := &boardCtl{}, &boardCtl{}
		bus1.Ctl, was.Ctl = c1, c2
		_, _ = ctl1, ctl2
		for _, s := range []*Server{bus1, was} { // the board gives the magic trick's view
			receiver, _ := s.Devices.Board("aa:02", "small-board", "1.0.0")
			s.Devices.SetMotion(receiver.Name, true)
			if err := s.Devices.SetMagic(devices.Magic{On: true, Giver: name, Receiver: receiver.Name}); err != nil {
				t.Fatal(err)
			}
		}
		d, _ := bus1.Devices.Get(name)
		by := d.Caller()
		var calls []boardCall
		for _, id := range boardOddIDs {
			calls = append(calls, boardCalls(by, id)...)
		}
		calls = append(calls, deckCalls(by)...)
		n1, n2 := 0, 0
		lastSeen := func(s *Server) time.Time { x, _ := s.Devices.Get(name); return x.LastSeen }
		for _, c := range calls {
			seen1, seen2 := lastSeen(bus1), lastSeen(was)
			code1, out1 := bus1.BoardCall(d, c.m, c.body)
			code2, out2 := asDevice(was, d, c.method, c.path, c.raw())
			what := fmt.Sprintf("%s: %T %s %s", name, c.m, c.method, c.path)
			if a, b := lastSeen(bus1) != seen1, lastSeen(was) != seen2; a != b {
				t.Errorf("%s: seen on the bus %v, replayed %v", what, a, b)
			}
			switch {
			case c.path == "/v1/state" && code1 == http.StatusOK && code2 == http.StatusOK:
				out2 = nil // the state's body: a board only reads its status
			case (code2 == http.StatusMovedPermanently || code2 == http.StatusNotFound) && !json.Valid(out2):
				out2 = nil // the redirect's HTML page or the mux's "404 page not found": a board only reads an error from it, and there is none
			}
			if code1 != code2 || string(out1) != string(out2) {
				t.Errorf("%s: bus %d %q, replayed %d %q", what, code1, out1, code2, out2)
			}
			l1, l2 := auditLines(t, bus1)[n1:], auditLines(t, was)[n2:]
			n1, n2 = n1+len(l1), n2+len(l2)
			if fmt.Sprint(lineWords(l1)) != fmt.Sprint(lineWords(l2)) {
				t.Errorf("%s: audit on the bus %v, replayed %v", what, lineWords(l1), lineWords(l2))
			}
			if a, b := c1.take(), c2.take(); fmt.Sprint(a) != fmt.Sprint(b) {
				t.Errorf("%s: the bus asked the controller %v, replayed %v", what, a, b)
			}
			if a, b := fmt.Sprint(bus1.held.view), fmt.Sprint(was.held.view); a != b {
				t.Errorf("%s: the giver's view on the bus %s, replayed %s", what, a, b)
			}
		}
		for _, r := range []string{"/v1/machines", "/v1/accounts"} {
			seen1, seen2 := lastSeen(bus1), lastSeen(was)
			code1, out1 := bus1.BoardRead(d, r)
			code2, out2 := asDevice(was, d, "GET", r, nil)
			if a, b := lastSeen(bus1) != seen1, lastSeen(was) != seen2; a != b {
				t.Errorf("%s: read %s: seen %v, replayed %v", name, r, a, b)
			}
			if code1 != code2 || string(out1) != string(out2) {
				t.Errorf("%s: read %s: %d %s, replayed %d %s", name, r, code1, out1, code2, out2)
			}
		}
	}
}

func lineWords(l []devices.AuditEntry) []string {
	var out []string
	for _, e := range l {
		out = append(out, fmt.Sprintf("%s|%s|%d|%s", e.Device, e.Action, e.Status, e.Detail))
	}
	return out
}

// A command whose caller isn't the board (a scope it doesn't hold, or
// another name) never reaches the bus.
func TestBoardCallerIsTheBoard(t *testing.T) {
	s, _ := newTestServer()
	c := &boardCtl{}
	s.Ctl = c
	panel, _ := s.Devices.Get("panel")
	for _, by := range []access.Caller{
		panel.Caller().Holding(access.Admin, access.Network),
		panel.Caller().Holding(access.Act, access.Local),
		{Kind: access.KindDevice, Name: "boss"},
		{},
	} {
		code, out := s.BoardCall(panel, agentdismiss.AgentDismissCommand{AgentID: "a1", Caller: by}, nil)
		if code != http.StatusInternalServerError || !strings.Contains(string(out), "isn't the board") {
			t.Errorf("caller %+v: %d %s", by, code, out)
		}
	}
	if calls := c.take(); len(calls) != 0 {
		t.Errorf("ran %v", calls)
	}
	if code, out := s.BoardCall(panel, agentdismiss.AgentDismissCommand{AgentID: "a1", Caller: panel.Caller()}, nil); code != http.StatusForbidden ||
		!strings.Contains(string(out), "panel may act, this needs admin") {
		t.Errorf("the board itself: %d %s", code, out)
	}
}

// A board's command for another machine's agent goes there only with an id
// the deck makes and one of the API's calls for an agent: an id with a "/",
// "?", "%" or ".." in it never reaches that machine, whatever the board's
// scope. An act board gets the refusal it always got ("needs admin", one
// line); an admin board gets "bad path". A real id still goes.
func TestBoardOddIDsNeverReachAnotherMachine(t *testing.T) {
	a, b, _, _, ctl := actPair(t)
	arrived := func() int {
		n := 0
		for _, l := range auditLines(t, b.s) {
			if strings.HasPrefix(l.Detail, "from studio") {
				n++
			}
		}
		return n
	}
	for _, scope := range []devices.Scope{devices.Act, devices.Admin} {
		d := devices.Device{Name: "panel", Scope: scope}
		for _, id := range []string{"k3f9a2@a/dismiss?", "k3f9a2@a/resume", "k3f9a2@a/%72ank?", "k3f9a2?@a", "k3f9a2@a/../x",
			"k3f9a2@a/", "k3f9a2@a/queue/q1/cancel", "k3f9a2@a/dismiss#"} {
			for _, c := range boardCalls(d.Caller(), id) {
				before := len(auditLines(t, a.s))
				code, out := a.s.BoardCall(d, c.m, c.body)
				if code < 400 {
					t.Errorf("%s %T for %q: %d %s", scope, c.m, id, code, out)
				}
				if scope == devices.Act && strings.HasSuffix(c.path, "/dismiss") {
					lines := auditLines(t, a.s)[before:]
					if code != http.StatusForbidden || len(lines) != 1 || lines[0].Detail != "refused: act, needs admin" {
						t.Errorf("act %T for %q: %d %s, lines %v", c.m, id, code, out, lineWords(lines))
					}
				}
			}
		}
	}
	if n := arrived(); n != 0 {
		t.Fatalf("%d calls with an odd id reached the other machine", n)
	}
	if answers, prompts, interrupts := ctl.seen(); len(answers)+len(prompts)+interrupts != 0 {
		t.Fatalf("the other machine ran %v %v %d", answers, prompts, interrupts)
	}
	panel := devices.Device{Name: "panel", Scope: devices.Act}
	if code, out := a.s.BoardCall(panel, agentinterrupt.AgentInterruptCommand{AgentID: "k3f9a2@a", Caller: panel.Caller()}, nil); code != http.StatusNoContent {
		t.Fatalf("a real call: %d %s", code, out)
	}
	if _, _, interrupts := ctl.seen(); interrupts != 1 || arrived() != 1 {
		t.Fatalf("the real call didn't reach the other machine once: %d", interrupts)
	}
}

// A board's command for an agent another action holds waits at most
// dispatchWait, then answers 409 with one line: a session runs its board's
// frames one at a time, so without the wait one held agent would stop the
// whole board (its replies, pings and events).
func TestBoardHeldAgent(t *testing.T) {
	old := dispatchWait
	dispatchWait = 100 * time.Millisecond
	t.Cleanup(func() { dispatchWait = old })
	s, _, _ := newQueueServer(t, "")
	panel := devices.Device{Name: "panel", Scope: devices.Act}
	by := panel.Caller()
	unlock := s.Commands().Locks().Lock("a1")
	defer unlock()
	for _, c := range []struct {
		m    bus.Message
		body any
	}{
		{agentprompt.AgentPromptCommand{AgentID: "a1", Text: "fix it", Caller: by}, map[string]any{"text": "fix it", "interrupt": false}},
		{agentanswer.AgentAnswerCommand{AgentID: "a1", PromptID: "p1", Key: "1", Caller: by}, map[string]string{"promptId": "p1", "key": "1"}},
		{agentinterrupt.AgentInterruptCommand{AgentID: "a1", Caller: by}, nil},
	} {
		before := len(auditLines(t, s))
		type answer struct {
			code int
			out  []byte
		}
		done := make(chan answer, 1)
		go func() { code, out := s.BoardCall(panel, c.m, c.body); done <- answer{code, out} }()
		var a answer
		select {
		case a = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%T: no answer: the call waited past its wait", c.m)
		}
		if a.code != http.StatusConflict || !strings.Contains(string(a.out), "busy with another action") {
			t.Errorf("%T: %d %s", c.m, a.code, a.out)
		}
		lines := auditLines(t, s)[before:]
		if len(lines) != 1 || lines[0].Status != http.StatusConflict || lines[0].Device != "panel" {
			t.Errorf("%T: lines %+v", c.m, lines)
		}
	}
}
