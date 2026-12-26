package machine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/machinelist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

func TestService_ListsTheMachines(t *testing.T) {
	b := bus.New(nil, nil, nil)
	Register(b, service(&fakeMachines{}))
	viewer := access.Caller{Kind: access.KindDevice, Name: "desk-viewer"}.Holding(access.View, access.Network)
	l, err := bus.Ask[machinelist.MachineListQuery, []machines.State](context.Background(), b, machinelist.MachineListQuery{Caller: viewer})
	if err != nil || len(l) != 1 || l[0].Name != "attic" || !l[0].Reachable {
		t.Fatalf("list: %+v %v", l, err)
	}
	// Alone: an empty list, never nil (the API answers [] for it).
	if l, err := service(nil).List(context.Background(), machinelist.MachineListQuery{}); err != nil || l == nil || len(l) != 0 {
		t.Fatalf("alone: %#v %v", l, err)
	}
	// A caller no listener checked holds nothing.
	if _, err := bus.Ask[machinelist.MachineListQuery, []machines.State](context.Background(), b, machinelist.MachineListQuery{}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("unchecked: %v", err)
	}
}

func body(b string) func() ([]byte, error) { return func() ([]byte, error) { return []byte(b), nil } }

// A call goes as the same call on the agent's own id there, with who asked
// and the scope they hold here.
func TestService_ForwardSendsWhoAskedAndTheirScope(t *testing.T) {
	f := &fakeMachines{reply: machines.Answer{Code: 204}}
	planner := access.Token("planner", "k3f9a2").Holding(access.Act, access.Network)
	sent, err := service(f).Forward(context.Background(), planner, "POST", "/v1/agents/b7c1d0@a/prompt", "b7c1d0@a", body(`{"text":"x"}`))
	if err != nil || sent.Machine != "attic" || sent.Answer.Code != 204 || sent.Waiting != nil {
		t.Fatalf("sent: %+v %v", sent, err)
	}
	c := f.sent[0]
	if c.By != "mcp:planner/k3f9a2@studio" || c.Scope != "act" || c.Method != "POST" || c.Path != "/v1/agents/b7c1d0/prompt" || string(c.Body) != `{"text":"x"}` {
		t.Fatalf("call: %+v", c)
	}
	// From this computer: admin.
	local := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	if _, err := service(f).Forward(context.Background(), local, "POST", "/v1/agents/b7c1d0@a/queue/qza1ynl/cancel", "b7c1d0@a", body("")); err != nil {
		t.Fatal(err)
	}
	if c := f.sent[1]; c.By != "local@studio" || c.Scope != "admin" || c.Path != "/v1/agents/b7c1d0/queue/qza1ynl/cancel" {
		t.Fatalf("call: %+v", c)
	}
}

// Apart: a change waits in the outbox, a read fails, and so does a change
// the outbox can't keep.
func TestService_ForwardWhileApart(t *testing.T) {
	f := &fakeMachines{away: true}
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	sent, err := service(f).Forward(context.Background(), by, "POST", "/v1/agents/b7c1d0@a/move", "b7c1d0@a", body(`{"slot":3}`))
	if err != nil || sent.Waiting == nil || sent.Position != 1 || sent.Machine != "attic" {
		t.Fatalf("change: %+v %v", sent, err)
	}
	_, err = service(f).Forward(context.Background(), by, "GET", "/v1/agents/b7c1d0@a/queue", "b7c1d0@a", body(""))
	var away *AwayError
	if !errors.As(err, &away) || away.Machine != "attic" || err.Error() != "attic is out of reach" {
		t.Fatalf("read: %v", err)
	}
	f.fail = errors.New("disk full")
	if _, err := service(f).Forward(context.Background(), by, "POST", "/v1/agents/b7c1d0@a/move", "b7c1d0@a", body(`{"slot":3}`)); !errors.As(err, &away) {
		t.Fatalf("outbox failed: %v", err)
	}
}

// Apart: the away rule. A queued prompt waits; an answer, a prompt for now
// and an interrupt are refused, with the machine and since when in the
// words, in the deck's time zone. The service asks the port not to keep
// them (wait false), so nothing is left in the outbox.
func TestService_ForwardAwayRule(t *testing.T) {
	zone := time.FixedZone("deck", 2*3600)
	since := time.Date(2026, 12, 26, 12, 2, 0, 0, time.UTC) // 14:02 in the deck's zone
	f := &fakeMachines{away: true, since: since}
	svc := NewService(func() Parts {
		return Parts{Machines: f, Commands: commands, Now: func() time.Time { return since.Add(time.Hour) }, Zone: zone}
	})
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	send := func(call, raw string) (Sent, error) {
		return svc.Forward(context.Background(), by, "POST", "/v1/agents/b7c1d0@a/"+call, "b7c1d0@a", body(raw))
	}
	if sent, err := send("prompt", `{"text":"later","mode":"queue"}`); err != nil || sent.Waiting == nil {
		t.Fatalf("queued prompt: %+v %v", sent, err)
	}
	for _, c := range []struct{ call, raw, want string }{
		{"answer", `{"promptId":"p1","key":"1"}`, "attic is out of reach since 14:02, so the answer was not sent. Answer again once attic is back"},
		{"prompt", `{"text":"now"}`, "attic is out of reach since 14:02, so the prompt was not sent. Queue it instead (mode queue): it waits up to 24 h and goes in when attic is back"},
		{"prompt", `{"text":"stop","mode":"interrupt"}`, "attic is out of reach since 14:02, so the prompt was not sent. Queue it instead (mode queue): it waits up to 24 h and goes in when attic is back"},
		{"interrupt", ``, "attic is out of reach since 14:02, so the interrupt was not sent. Try again once attic is back"},
	} {
		_, err := send(c.call, c.raw)
		var away *AwayError
		if !errors.As(err, &away) || away.Machine != "attic" || err.Error() != c.want {
			t.Errorf("%s %s: %v\nwant: %s", c.call, c.raw, err, c.want)
		}
	}
}

// Nothing the forward rule refuses is sent, and its body isn't read.
func TestService_ForwardRefusesOddCalls(t *testing.T) {
	f := &fakeMachines{}
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	read := func() ([]byte, error) { t.Fatal("the body was read"); return nil, nil }
	for _, c := range []struct{ path, id string }{
		{"/v1/agents/b7c1d0@a/dismiss?/interrupt", "b7c1d0@a"},
		{"/v1/agents/b7c1d0@a/%72ank", "b7c1d0@a"},
		{"/v1/agents/b7c1d0@a/./interrupt", "b7c1d0@a"},
		{"/v1/agents/b7c1d0@a/", "b7c1d0@a"},
		{"/v1/agents/b7c1d0@a/nothing", "b7c1d0@a"},
		{"/v1/agents/b7c1d0@a/queue//cancel", "b7c1d0@a"},
		{"/v1/agents/b7c1d0?@a/interrupt", "b7c1d0?@a"},
		{"/v1/agents/B7C1D0@a/interrupt", "B7C1D0@a"},
		{"/v1/agents/b7c1d0@a/interrupt", "c9d2e1@a"}, // the path isn't the id's
	} {
		if _, err := service(f).Forward(context.Background(), by, "POST", c.path, c.id, read); err != ErrBadPath || err.Error() != "bad path" {
			t.Errorf("%s: %v", c.path, err)
		}
	}
	if _, err := service(f).Forward(context.Background(), by, "POST", "/v1/agents/b7c1d0@z/interrupt", "b7c1d0@z", read); !errors.Is(err, apperrors.ErrMissing) ||
		err.Error() != "no machine of this workspace has the tag in b7c1d0@z" {
		t.Errorf("unknown tag: %v", err)
	}
	if _, err := service(nil).Forward(context.Background(), by, "POST", "/v1/agents/b7c1d0@a/interrupt", "b7c1d0@a", read); !errors.Is(err, apperrors.ErrMissing) {
		t.Errorf("no workspace: %v", err)
	}
	if len(f.sent) != 0 {
		t.Fatalf("sent: %+v", f.sent)
	}
}

func received(scope, method, path string) machines.Call {
	return machines.Call{Key: "k1", By: "mcp:planner@studio", Scope: scope, Method: method, Path: path}
}

// A received call holds the scope of who asked there, never the machine's
// own (admin): an act caller may act here and nothing more, a view caller
// may only read.
func TestService_AdmitChecksWhoAskedNotTheMachine(t *testing.T) {
	studio := devices.Device{Name: "studio", Kind: devices.Node, Scope: access.Admin}
	s := service(nil)
	for _, c := range []struct {
		scope, method, path string
		ok                  bool
		need                access.Scope
	}{
		{"act", "POST", "/v1/agents/k3f9a2/prompt", true, ""},
		{"act", "POST", "/v1/agents/k3f9a2/interrupt", true, ""},
		{"act", "POST", "/v1/agents/k3f9a2/queue/qza1ynl/cancel", true, ""},
		{"act", "GET", "/v1/agents/k3f9a2/queue", true, ""},
		{"act", "POST", "/v1/agents/k3f9a2/dismiss", false, access.Admin},
		{"act", "PUT", "/v1/agents/k3f9a2/rank", false, access.Admin},
		{"view", "GET", "/v1/agents/k3f9a2/queue", true, ""},
		{"view", "POST", "/v1/agents/k3f9a2/prompt", false, access.Act},
		{"view", "POST", "/v1/agents/k3f9a2/interrupt", false, access.Act},
		{"admin", "POST", "/v1/agents/k3f9a2/dismiss", true, ""},
		{"admin", "PUT", "/v1/agents/k3f9a2/rank", true, ""},
		{"", "POST", "/v1/agents/k3f9a2/interrupt", true, ""}, // a machine from before 0.8.0: act
		{"", "POST", "/v1/agents/k3f9a2/dismiss", false, access.Admin},
	} {
		a, err := s.Admit(studio, received(c.scope, c.method, c.path))
		d := a.From
		if c.ok {
			want := access.Scope(c.scope)
			if want == "" {
				want = access.Act
			}
			if err != nil || d.Scope != want || d.Name != "studio" {
				t.Errorf("%s %s as %q: %+v %v", c.method, c.path, c.scope, d, err)
			}
			continue
		}
		var refused *bus.RefusedError
		if !errors.As(err, &refused) || refused.Need != c.need || !errors.Is(err, apperrors.ErrForbidden) {
			t.Errorf("%s %s as %q: %v", c.method, c.path, c.scope, err)
			continue
		}
		scope := c.scope
		if scope == "" {
			scope = "act"
		}
		if want := "mcp:planner@studio may " + scope + ", this needs " + string(c.need); !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s %s: %q, want %q", c.method, c.path, err, want)
		}
	}
	// Never more than the machine itself holds here.
	lowered := studio
	lowered.Scope = access.Act
	if _, err := s.Admit(lowered, received("admin", "POST", "/v1/agents/k3f9a2/dismiss")); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("an act machine's admin caller: %v", err)
	}
	if a, err := s.Admit(lowered, received("admin", "POST", "/v1/agents/k3f9a2/interrupt")); err != nil || a.From.Scope != access.Act {
		t.Errorf("an act machine's admin caller, interrupt: %+v %v", a, err)
	}
	if _, err := s.Admit(studio, received("root", "POST", "/v1/agents/k3f9a2/interrupt")); err != ErrBadScope {
		t.Errorf("no such scope: %v", err)
	}
	// A command that works on this computer only never comes from another.
	if _, err := s.Admit(studio, received("admin", "POST", "/v1/agents/k3f9a2/focus")); !errors.Is(err, apperrors.ErrLocalOnly) {
		t.Errorf("local only: %v", err)
	}
}

// A received call must read, with the forward rule, as one of the API's
// calls for one of this machine's own agents, with the method of its
// command; anything else never runs.
func TestService_AdmitRefusesOddCalls(t *testing.T) {
	studio := devices.Device{Name: "studio", Kind: devices.Node, Scope: access.Admin}
	s := service(nil)
	for _, c := range []struct{ method, path string }{
		{"POST", "/v1/agents/k3f9a2/dismiss?/interrupt"},
		{"POST", "/v1/agents/k3f9a2?/interrupt"},
		{"POST", "/v1/agents/k3f9a2/interrupt?x=1"},
		{"POST", "/v1/agents/k3f9a2/interrupt#"},
		{"PUT", "/v1/agents/k3f9a2/%72ank"},
		{"POST", "/v1/agents/k3f9a2%2Fdismiss/interrupt"},
		{"POST", "/v1/agents/k3f9a2/../k3f9a2/dismiss"},
		{"POST", "/v1/agents/k3f9a2/queue/../../dismiss/cancel"},
		{"POST", "/v1/agents/k3f9a2@a/interrupt"}, // never on to a third machine
		{"POST", "/v1/agents/K3F9A2/interrupt"},
		{"POST", "/v1/agents/k3f9a2/nothing"},
		{"POST", "/v1/restore"},
		{"PUT", "/v1/links/k3f9a2/b7c1d0"},
		{"GET", "/v1/agents/k3f9a2/prompt"}, // a call with another method
		{"POST", "/v1/agents/k3f9a2/rank"},
		{"DELETE", "/v1/agents/k3f9a2/queue/qza1ynl/cancel"},
		{"POST", "/v1/agents/k3f9a2/move"}, // a call the bus doesn't have (in this test)
	} {
		if _, err := s.Admit(studio, received("admin", c.method, c.path)); err != ErrBadPath {
			t.Errorf("%s %s: %v", c.method, c.path, err)
		}
	}
	if _, err := NewService(func() Parts { return Parts{} }).Admit(studio, received("admin", "POST", "/v1/agents/k3f9a2/interrupt")); err != ErrBadPath {
		t.Errorf("no commands: %v", err)
	}
	if !strings.Contains(ErrBadPath.Error(), "bad path") || !errors.Is(ErrBadPath, apperrors.ErrInvalid) {
		t.Error(ErrBadPath)
	}
}

// An admitted call names the command it stands for, the agent and, for a
// queue cancel, the queued prompt: what the receiver sends on its bus.
func TestService_AdmitNamesTheCommand(t *testing.T) {
	studio := devices.Device{Name: "studio", Kind: devices.Node, Scope: access.Admin}
	s := service(nil)
	for _, c := range []struct {
		method, path string
		want         Admitted
	}{
		{"POST", "/v1/agents/k3f9a2/prompt", Admitted{Route: "POST /v1/agents/{id}/prompt", AgentID: "k3f9a2"}},
		{"GET", "/v1/agents/k3f9a2/queue", Admitted{Route: "GET /v1/agents/{id}/queue", AgentID: "k3f9a2"}},
		{"POST", "/v1/agents/k3f9a2/queue/q-1_x.y/cancel", Admitted{Route: "POST /v1/agents/{id}/queue/{qid}/cancel", AgentID: "k3f9a2", QueueID: "q-1_x.y"}},
		{"PUT", "/v1/agents/b7c1d0/rank", Admitted{Route: "PUT /v1/agents/{id}/rank", AgentID: "b7c1d0"}},
	} {
		a, err := s.Admit(studio, received("admin", c.method, c.path))
		c.want.From = studio
		if err != nil || a.From != c.want.From || a.Route != c.want.Route || a.AgentID != c.want.AgentID || a.QueueID != c.want.QueueID || len(a.Body) != 0 {
			t.Errorf("%s %s: %+v %v, want %+v", c.method, c.path, a, err, c.want)
		}
	}
	// A refused call names none.
	if a, err := s.Admit(studio, received("view", "POST", "/v1/agents/k3f9a2/prompt")); err == nil || a.Route != "" || a.AgentID != "" {
		t.Errorf("refused: %+v %v", a, err)
	}
}

// B7: a refusal says why and what to do when the scope of who asked isn't
// the whole story: a machine older than 0.8.0 names no scope, so its calls
// only act; and a caller's admin is cut to the machine's own scope.
func TestService_AdmitSaysWhyAMachineIsRefused(t *testing.T) {
	old07 := devices.Device{Name: "old07", Kind: devices.Node, Scope: access.Admin}
	s := service(nil)
	call := received("", "PUT", "/v1/agents/k3f9a2/rank")
	call.By = "local@old07"
	_, err := s.Admit(old07, call)
	want := "local@old07 may act, this needs admin: old07 runs agents deck older than 0.8.0, which doesn't say who asked there, " +
		"so its calls may only act here. Update agents deck on old07 to make this change from there, or make it on the machine the agent runs on"
	if err == nil || err.Error() != want || !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("a 0.7 machine's rank:\n got %v\nwant %s", err, want)
	}

	lowered := devices.Device{Name: "studio", Kind: devices.Node, Scope: access.Act}
	_, err = s.Admit(lowered, received("admin", "POST", "/v1/agents/k3f9a2/dismiss"))
	want = "mcp:planner@studio may act, this needs admin: studio itself may only act here: agentctl devices scope studio admin"
	if err == nil || err.Error() != want {
		t.Errorf("an act machine's admin caller:\n got %v\nwant %s", err, want)
	}

	// Only who asked: no reason to add.
	_, err = s.Admit(old07, received("act", "POST", "/v1/agents/k3f9a2/dismiss"))
	if want := "mcp:planner@studio may act, this needs admin"; err == nil || err.Error() != want {
		t.Errorf("an act caller: %v, want %s", err, want)
	}
}

// A machine older than this call answers "bad path": the error says to
// update it. A status that isn't a success or an error status answers 502.
func TestService_SendOldOrOddPeer(t *testing.T) {
	by := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	f := &fakeMachines{reply: machines.Answer{Code: 400, Body: []byte(`{"error":"bad path"}` + "\n")}}
	_, err := service(f).Send(context.Background(), by, "attic", "POST", "/v1/agents", []byte(`{"folder":"/work/shop"}`))
	var r *apperrors.Refusal
	if !errors.As(err, &r) || r.Status != 502 || r.Reason != "attic runs an older agents deck that can't start or bring back agents for another machine: update it" {
		t.Fatalf("old peer: %v", err)
	}
	for _, code := range []int{1000, 0, -1, 100, 302, 600} {
		f := &fakeMachines{reply: machines.Answer{Code: code, Body: []byte(`{}`)}}
		a, err := service(f).Send(context.Background(), by, "attic", "POST", "/v1/restore", []byte(`{}`))
		if err != nil || a.Code != 502 {
			t.Errorf("code %d: %d %v", code, a.Code, err)
		}
	}
	for _, code := range []int{200, 202, 403, 503} {
		f := &fakeMachines{reply: machines.Answer{Code: code, Body: []byte(`{}`)}}
		if a, err := service(f).Send(context.Background(), by, "attic", "POST", "/v1/restore", []byte(`{}`)); err != nil || a.Code != code {
			t.Errorf("code %d: %d %v", code, a.Code, err)
		}
	}
}
