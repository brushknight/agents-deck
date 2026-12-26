package decklink

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/hatset"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/sessionadd"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
)

// recordingDeck is the server's deck that notes what each board call was.
type recordingDeck struct {
	ServerDeck
	mu     sync.Mutex
	sent   []bus.Message
	bodies []any
	read   []string
	by     []devices.Device
}

func (d *recordingDeck) Call(dev devices.Device, m bus.Message, body any) (int, []byte) {
	d.mu.Lock()
	d.sent, d.bodies, d.by = append(d.sent, m), append(d.bodies, body), append(d.by, dev)
	d.mu.Unlock()
	return d.ServerDeck.Call(dev, m, body)
}

func (d *recordingDeck) Read(dev devices.Device, route string) (int, []byte) {
	d.mu.Lock()
	d.read, d.by = append(d.read, route), append(d.by, dev)
	d.mu.Unlock()
	return d.ServerDeck.Read(dev, route)
}

func (d *recordingDeck) take() (sent []bus.Message, read []string, by []devices.Device) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sent, read, by = d.sent, d.read, d.by
	d.sent, d.bodies, d.read, d.by = nil, nil, nil, nil
	return
}

func (d *recordingDeck) takeBodies() (sent []bus.Message, bodies []any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sent, bodies = d.sent, d.bodies
	d.sent, d.bodies, d.read, d.by = nil, nil, nil, nil
	return
}

// commandFrames are frames for every Deck Link command, each kind of call
// a command makes (a list and a cancel for queue, an agent's and a
// folder's hat for set_hat).
var commandFrames = map[string][]*linkpb.Frame{
	"get_state":      {{Body: &linkpb.Frame_GetState{GetState: &linkpb.GetState{}}}},
	"list_hats":      {{Body: &linkpb.Frame_ListHats{ListHats: &linkpb.ListHats{}}}},
	"list_live":      {{Body: &linkpb.Frame_ListLive{ListLive: &linkpb.ListLive{}}}},
	"answer":         {{Body: &linkpb.Frame_Answer{Answer: &linkpb.Answer{AgentId: "a1", PromptId: "p1", Key: "1"}}}},
	"focus":          {{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: "a1"}}}},
	"interrupt":      {{Body: &linkpb.Frame_Interrupt{Interrupt: &linkpb.Interrupt{AgentId: "a1"}}}},
	"send_prompt":    {{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: "a1", Text: "fix the test"}}}},
	"queue":          {{Body: &linkpb.Frame_Queue{Queue: &linkpb.Queue{AgentId: "a1"}}}, {Body: &linkpb.Frame_Queue{Queue: &linkpb.Queue{AgentId: "a1", CancelId: "q1"}}}},
	"list_machines":  {{Body: &linkpb.Frame_ListMachines{ListMachines: &linkpb.ListMachines{}}}},
	"get_links":      {{Body: &linkpb.Frame_GetLinks{GetLinks: &linkpb.GetLinks{}}}},
	"dismiss":        {{Body: &linkpb.Frame_Dismiss{Dismiss: &linkpb.Dismiss{AgentId: "c3"}}}},
	"resume":         {{Body: &linkpb.Frame_Resume{Resume: &linkpb.Resume{AgentId: "c3"}}}},
	"move":           {{Body: &linkpb.Frame_Move{Move: &linkpb.Move{AgentId: "a1", Slot: 3}}}},
	"move_attention": {{Body: &linkpb.Frame_MoveAttention{MoveAttention: &linkpb.MoveAttention{AgentId: "a1", Slot: 2}}}},
	"stash":          {{Body: &linkpb.Frame_Stash{Stash: &linkpb.Stash{}}}},
	"magic_view":     {{Body: &linkpb.Frame_MagicView{MagicView: &linkpb.MagicView{}}}},
	"order":          {{Body: &linkpb.Frame_Order{Order: &linkpb.Order{AgentIds: []string{"b2", "a1"}}}}},
	"restore":        {{Body: &linkpb.Frame_Restore{Restore: &linkpb.Restore{}}}},
	"set_hat":        {{Body: &linkpb.Frame_SetHat{SetHat: &linkpb.SetHat{AgentId: "a1", Shape: "cap"}}}, {Body: &linkpb.Frame_SetHat{SetHat: &linkpb.SetHat{Folder: "/work/shop", Shape: "cap"}}}},
	"add_live":       {{Body: &linkpb.Frame_AddLive{AddLive: &linkpb.AddLive{SessionId: "s1", Slot: -1}}}},
	"handoff":        {{Body: &linkpb.Frame_Handoff{Handoff: &linkpb.Handoff{AgentId: "a1", Account: "work"}}}},
	"hatch_pet":      {{Body: &linkpb.Frame_HatchPet{HatchPet: &linkpb.HatchPet{AgentId: "a1"}}}},
	"list_accounts":  {{Body: &linkpb.Frame_ListAccounts{ListAccounts: &linkpb.ListAccounts{}}}},
	"start_agent":    {{Body: &linkpb.Frame_StartAgent{StartAgent: &linkpb.StartAgent{Folder: "/work/shop", Prompt: "fix the test"}}}},
}

// Every Deck Link command sends what Commands lists for it (or reads what
// Reads names), each listed command or query is sent by some frame, and
// the caller is always the board as the registry has it: its name and its
// scope, never more.
func TestFramesSendTheirCommands(t *testing.T) {
	rec, b, board := recordedBoard(t, "oled-tile-cmds01")

	fields := (&linkpb.Frame{}).ProtoReflect().Descriptor().Fields()
	seq := uint32(10)
	for i := range fields.Len() {
		fd := fields.Get(i)
		if n := fd.Number(); !(n >= 30 && n < 50 || n >= 70 && n < 90) {
			continue
		}
		name := string(fd.Name())
		frames := commandFrames[name]
		if len(frames) == 0 {
			t.Errorf("no test frame for command %s", name)
			continue
		}
		reached := map[reflect.Type]bool{}
		for _, f := range frames {
			seq++
			f.Seq = seq
			if got := f.ProtoReflect().WhichOneof(fd.ContainingOneof()); got == nil || got.Name() != protoreflect.Name(name) {
				t.Fatalf("test frame for %s is a %v", name, got)
			}
			b.send(f)
			b.reply(seq)
			sent, read, by := rec.take()
			for _, d := range by {
				if d.Name != board.Name || d.Scope != board.Scope {
					t.Errorf("%s: the deck ran it for %s (%s), not the board %s (%s)", name, d.Name, d.Scope, board.Name, board.Scope)
				}
			}
			if route, ok := Reads[name]; ok {
				if len(sent) != 0 || len(read) != 1 || "GET "+read[0] != route {
					t.Errorf("%s: sent %v, read %v; want a read of %s", name, sent, read, route)
				}
				continue
			}
			if len(sent) != 1 || len(read) != 0 {
				t.Errorf("%s: sent %v, read %v; want one message", name, sent, read)
				continue
			}
			m := sent[0]
			if want := board.Caller(); m.By() != want {
				t.Errorf("%s: %T is sent as %+v, want the board %+v", name, m, m.By(), want)
			}
			listed := false
			for _, l := range Commands[name] {
				if reflect.TypeOf(l) == reflect.TypeOf(m) {
					listed = true
				}
			}
			if !listed {
				t.Errorf("%s sends %T, which Commands doesn't list for it", name, m)
			}
			reached[reflect.TypeOf(m)] = true
		}
		for _, l := range Commands[name] {
			if !reached[reflect.TypeOf(l)] {
				t.Errorf("%s: no test frame sends %T", name, l)
			}
		}
	}
}

// The board's scope is the registry's: a view board's command is refused
// with one audit line, as before, and nothing runs.
func TestBoardScopeOnTheBus(t *testing.T) {
	srv, ctl := testDeck(t)
	b := start(t, srv, Binary)
	b.send(hi("oled-tile-scope1"))
	b.next()
	_ = srv.Devices.Approve("oled-tile-scope1")
	for f := b.next(); f.GetWelcome() == nil || !f.GetWelcome().Approved; f = b.next() {
	}
	before := len(auditLines(t, srv))
	for i, c := range []struct {
		f    *linkpb.Frame
		want string
	}{
		{&linkpb.Frame{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: "a1"}}}, "result 403 oled-tile-scope1 may view, this needs act"},
		{&linkpb.Frame{Body: &linkpb.Frame_Dismiss{Dismiss: &linkpb.Dismiss{AgentId: "a1"}}}, "result 403 oled-tile-scope1 may view, this needs admin"},
		// An id the deck doesn't make asks for the scope the API read
		// from its path: "/" in it is admin.
		{&linkpb.Frame{Body: &linkpb.Frame_Focus{Focus: &linkpb.Focus{AgentId: "a1/dismiss"}}}, "result 403 oled-tile-scope1 may view, this needs admin"},
		{&linkpb.Frame{Body: &linkpb.Frame_ListLive{ListLive: &linkpb.ListLive{}}}, "result 403 oled-tile-scope1 may view, this needs admin"},
	} {
		seq := uint32(20 + i)
		c.f.Seq = seq
		b.send(c.f)
		if got := b.reply(seq); got != c.want {
			t.Errorf("%T: %s, want %s", c.f.Body, got, c.want)
		}
	}
	if len(ctl.calls) != 0 {
		t.Errorf("refused commands ran: %v", ctl.calls)
	}
	lines := auditLines(t, srv)[before:]
	if len(lines) != 4 {
		t.Fatalf("audit: %d lines, want one per refusal:\n%+v", len(lines), lines)
	}
	for _, l := range lines {
		if l.Device != "oled-tile-scope1" || l.Status != 403 || !strings.HasPrefix(l.Detail, "refused: view, needs ") {
			t.Errorf("audit line %+v", l)
		}
	}
}

func auditLines(t *testing.T, srv *server.Server) []devices.AuditEntry {
	t.Helper()
	b, _ := os.ReadFile(srv.Audit.Path)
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

// startDeck is start with a deck of the test's own.
func startDeck(t *testing.T, deck Deck, mode Mode) *board {
	t.Helper()
	deckEnd, boardEnd := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); deckEnd.Close(); boardEnd.Close() })
	s := NewSession(deck, deckEnd, "test")
	s.RecheckEvery, s.Debounce = 50*time.Millisecond, 20*time.Millisecond
	go func() { _ = s.Run(ctx) }()
	return &board{t: t, conn: boardEnd, mode: mode}
}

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
		return fmt.Sprintf("reply %T", f.Body)
	}
}

// recordedBoard is an act board, approved, on a deck that records its calls.
func recordedBoard(t *testing.T, name string) (*recordingDeck, *board, devices.Device) {
	t.Helper()
	srv, _ := testDeck(t)
	rec := &recordingDeck{ServerDeck: ServerDeck{srv}}
	b := startDeck(t, rec, Binary)
	b.send(hi(name))
	b.next() // Welcome, waiting for approval
	_ = srv.Devices.Approve(name)
	_ = srv.Devices.SetScope(name, access.Act)
	for f := b.next(); f.GetWelcome() == nil || !f.GetWelcome().Approved; f = b.next() {
	}
	d, _ := srv.Devices.Get(name)
	rec.take()
	return rec, b, d
}

// The fields a frame's command is built from: add_live's slot (0 is a
// slot, -1 is none) and set_hat's target (an agent id wins over a folder).
func TestFrameFieldsInTheirCommand(t *testing.T) {
	rec, b, board := recordedBoard(t, "oled-tile-cmds02")
	by := board.Caller()
	for i, c := range []struct {
		f    *linkpb.Frame
		want bus.Message
		body string
	}{
		{&linkpb.Frame{Body: &linkpb.Frame_AddLive{AddLive: &linkpb.AddLive{SessionId: "s1", Slot: 0}}}, sessionadd.SessionAddCommand{SessionID: "s1", Slot: 0, Caller: by}, `{"slot":0}`},
		{&linkpb.Frame{Body: &linkpb.Frame_AddLive{AddLive: &linkpb.AddLive{SessionId: "s1", Slot: 7}}}, sessionadd.SessionAddCommand{SessionID: "s1", Slot: 7, Caller: by}, `{"slot":7}`},
		{&linkpb.Frame{Body: &linkpb.Frame_AddLive{AddLive: &linkpb.AddLive{SessionId: "s1", Slot: -1}}}, sessionadd.SessionAddCommand{SessionID: "s1", Slot: -1, Caller: by}, `null`},
		{&linkpb.Frame{Body: &linkpb.Frame_SetHat{SetHat: &linkpb.SetHat{AgentId: "a1", Folder: "/work/shop", Shape: "cap"}}},
			hatset.AgentHatSetCommand{AgentID: "a1", Shape: "cap", Caller: by}, `{"auto":false,"color":"","shape":"cap"}`},
		{&linkpb.Frame{Body: &linkpb.Frame_SetHat{SetHat: &linkpb.SetHat{Folder: "/work/shop", Shape: "cap"}}},
			hatset.HatSetCommand{Folder: "/work/shop", Shape: "cap", Caller: by}, `{"auto":false,"color":"","folder":"/work/shop","shape":"cap"}`},
	} {
		seq := uint32(40 + i)
		c.f.Seq = seq
		b.send(c.f)
		b.reply(seq)
		sent, bodies := rec.takeBodies()
		if len(sent) != 1 || !reflect.DeepEqual(sent[0], c.want) {
			t.Errorf("%T: sent %+v, want %+v", c.f.Body, sent, c.want)
			continue
		}
		if got, _ := json.Marshal(bodies[0]); string(got) != c.body {
			t.Errorf("%T: body %s, want %s", c.f.Body, got, c.body)
		}
	}
}
