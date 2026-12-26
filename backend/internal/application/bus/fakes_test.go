package bus

import (
	"context"
	"fmt"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// pokeCommand is a made-up command aimed at an agent.
type pokeCommand struct {
	AgentID string
	Caller  access.Caller
	need    access.Scope
	surface access.Surface
}

func (pokeCommand) Name() string { return "POST /v1/agents/{id}/poke" }
func (c pokeCommand) Need() access.Scope {
	if c.need == "" {
		return access.Act
	}
	return c.need
}
func (c pokeCommand) Surface() access.Surface {
	if c.surface == 0 {
		return access.Network
	}
	return c.surface
}
func (c pokeCommand) By() access.Caller { return c.Caller }
func (c pokeCommand) Agent() string     { return c.AgentID }

// waveCommand names an agent but doesn't wait for its lock.
type waveCommand struct{ pokeCommand }

func (waveCommand) Name() string { return "POST /v1/agents/{id}/wave" }
func (waveCommand) Unlocked()    {}

// lookQuery is a made-up query.
type lookQuery struct{ Caller access.Caller }

func (lookQuery) Name() string            { return "GET /v1/look" }
func (lookQuery) Need() access.Scope      { return access.View }
func (lookQuery) Surface() access.Surface { return access.Network }
func (q lookQuery) By() access.Caller     { return q.Caller }

// fakeAudit keeps the lines the bus writes.
type fakeAudit struct {
	mu    sync.Mutex
	lines []string
}

func (a *fakeAudit) Command(_ context.Context, by access.Caller, action string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lines = append(a.lines, fmt.Sprintf("%s %s: %v", by, action, err))
}

func (a *fakeAudit) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.lines...)
}

// fakeTraffic keeps the commands that went through.
type fakeTraffic struct {
	mu    sync.Mutex
	calls []string
}

func (t *fakeTraffic) Command(_ context.Context, by access.Caller, action string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls = append(t.calls, by.String()+" "+action)
}

func (t *fakeTraffic) all() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.calls...)
}

var (
	board = access.Caller{Kind: access.KindDevice, Name: "desk-panel"}
	here  = access.Caller{Kind: access.KindLocal}
)

// pairCommand names two agents, so it writes its own audit action.
type pairCommand struct {
	A, B   string
	Caller access.Caller
}

func (pairCommand) Name() string            { return "PUT /v1/pairs/{a}/{b}" }
func (pairCommand) Need() access.Scope      { return access.Admin }
func (pairCommand) Surface() access.Surface { return access.Network }
func (c pairCommand) By() access.Caller     { return c.Caller }
func (c pairCommand) Action() string        { return "PUT /v1/pairs/" + c.A + "/" + c.B }
