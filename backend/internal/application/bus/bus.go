// Package bus is the one dispatcher every transport sends its commands and
// queries through, so they all get the same steps: the scope and surface
// check, one action per agent at a time, the audit line and traffic. A
// handler is a service method; the bus keeps one map from message type to
// handler and nothing else.
package bus

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// Message is a command or a query. Name is its audit action, as the web
// API writes it ("POST /v1/agents/{id}/answer"); Need and Surface say what
// it takes; By is who sent it, as the transport checked it.
type Message interface {
	Name() string
	Need() access.Scope
	Surface() access.Surface
	By() access.Caller
}

// Aimed is a message that names an agent. Send holds that agent's lock
// while the handler runs, unless the message is Unlocked, and the agent's
// id fills {id} in its audit action.
type Aimed interface {
	Message
	Agent() string
}

// Acted is a message that writes its own audit action: one that names more
// than one agent (a link between two), or a query with no route of its own.
// An Acted message is never Aimed: the agent it waits for and the action it
// writes would then be two answers to one question.
type Acted interface {
	Action() string
}

// Unlocked is an Aimed message that doesn't wait for the agent's lock (it
// changes nothing the agent does: raising its window).
type Unlocked interface {
	Unlocked()
}

// LockedIf is an Aimed message that says, message by message, whether Send
// takes the agent's lock for it. A handler that skips the bus's lock can
// take it itself, for the part that needs it (Lock).
type LockedIf interface {
	Locked() bool
}

// Reported is a result that words its own audit lines: a command whose
// line has always said what happened (the agent it started, how each
// restart went) rather than the action and how it ended. Send writes these
// lines in place of its own, and none when there are none (a call that
// stopped at a wrong argument, before it did anything). A refusal, a wait
// for the agent that gave up and a panic still get Send's own line.
type Reported interface {
	Lines() []Line
}

// Line is one audit line a Reported result words, as the audit log keeps
// it.
type Line struct {
	Action string
	Status int    // the audit log's status: an HTTP status code
	Detail string // "" for none
	To     string // the agent it acted on, recorded as traffic; "" for none
}

// LineAudit is an Audit that writes a Line as it is worded. Without it,
// Send writes a Line as a command's line: its Action, and the handler's
// error.
type LineAudit interface {
	Line(ctx context.Context, by access.Caller, l Line)
}

// AgentTraffic is a Traffic that records a call to an agent by its id (a
// Line's To).
type AgentTraffic interface {
	Agent(ctx context.Context, by access.Caller, id string)
}

// Handler runs one message: a service method.
type Handler[M Message, R any] func(ctx context.Context, m M) (R, error)

// Audit writes one line per command: done, failed or refused. action is
// the message's Name with its agent filled in.
type Audit interface {
	Command(ctx context.Context, by access.Caller, action string, err error)
}

// Traffic records a command that went through (err is nil).
type Traffic interface {
	Command(ctx context.Context, by access.Caller, action string)
}

// Bus dispatches messages. Build it with New, register every handler at
// start, then Send and Ask from any goroutine.
type Bus struct {
	locks   *agentlock.Locks
	audit   Audit
	traffic Traffic

	mu       sync.RWMutex
	handlers map[reflect.Type]any
}

// New is a bus whose agent locks are locks (nil: its own). The agent lock
// is shared with whatever else acts on agents outside the bus (the queue
// worker, restarts), so they still take turns. audit and traffic may be nil.
func New(locks *agentlock.Locks, audit Audit, traffic Traffic) *Bus {
	if locks == nil {
		locks = &agentlock.Locks{}
	}
	return &Bus{locks: locks, audit: audit, traffic: traffic, handlers: map[reflect.Type]any{}}
}

// Register makes h the handler for messages of type M. A second handler
// for the same type is a wiring mistake: it panics.
func Register[M Message, R any](b *Bus, h Handler[M, R]) {
	t := reflect.TypeFor[M]()
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.handlers[t]; ok {
		panic("bus: two handlers for " + t.String())
	}
	b.handlers[t] = h
}

// Locks are the agent locks the bus takes: work on agents outside the bus
// (the queue worker) takes the same ones.
func (b *Bus) Locks() *agentlock.Locks { return b.locks }

// Messages is every registered message type, as its zero value, sorted by
// Name: tests walk it (each command's scope, route and docs row).
func (b *Bus) Messages() []Message {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]Message, 0, len(b.handlers))
	for t := range b.handlers {
		out = append(out, reflect.Zero(t).Interface().(Message))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// ErrNoHandler: nothing was registered for the message (a wiring mistake).
var ErrNoHandler = errors.New("bus: no handler")

// ErrPanic: the handler panicked. The bus logs the stack and returns this.
var ErrPanic = errors.New("the action failed unexpectedly")

// RefusedError is a message the bus refused before running it.
type RefusedError struct {
	By   access.Caller
	Need access.Scope
	// LocalOnly: the message works on this computer only and came in from
	// the network.
	LocalOnly bool
	// Why says why the caller holds no more, and what to do, when the
	// scope alone doesn't (a call from an older machine, say).
	Why string
}

func (e *RefusedError) Error() string {
	if e.LocalOnly {
		return "this works on this computer only"
	}
	msg := fmt.Sprintf("%s may %s, this needs %s", e.By, scopeName(e.By.Scope), e.Need)
	if e.Why != "" {
		msg += ": " + e.Why
	}
	return msg
}

func scopeName(s access.Scope) string {
	if s == "" {
		return "nothing"
	}
	return string(s)
}

func (e *RefusedError) Unwrap() error {
	if e.LocalOnly {
		return apperrors.ErrLocalOnly
	}
	return apperrors.ErrForbidden
}

// Send runs a command, in this order: recover from a panic; check the
// caller's scope against Need and where it came in against Surface; take
// the agent's lock when it names one; call the handler; write the audit
// line (refusals too); record traffic when it went through.
func Send[M Message, R any](ctx context.Context, b *Bus, m M) (r R, err error) {
	action := Action(m)
	ran := false // the handler returned: a Reported result words the lines
	defer func() {
		if rep, ok := any(r).(Reported); ok && ran {
			b.report(ctx, m.By(), rep.Lines(), err)
			return
		}
		if b.audit != nil {
			b.audit.Command(ctx, m.By(), action, err)
		}
		if err == nil && b.traffic != nil {
			b.traffic.Command(ctx, m.By(), action)
		}
	}()
	if err := check(m); err != nil {
		return r, err
	}
	if a, ok := any(m).(Aimed); ok {
		_, free := any(m).(Unlocked)
		if l, ok := any(m).(LockedIf); ok && !l.Locked() {
			free = true
		}
		if !free {
			unlock, err := b.lock(ctx, a.Agent())
			if err != nil {
				return r, err
			}
			defer unlock()
		}
	}
	r, err = call[M, R](ctx, b, m)
	ran = !errors.Is(err, ErrPanic) && !errors.Is(err, ErrNoHandler)
	return r, err
}

// report writes a Reported result's lines, and records traffic for the
// ones that name the agent they acted on.
func (b *Bus) report(ctx context.Context, by access.Caller, lines []Line, err error) {
	for _, l := range lines {
		if a, ok := b.audit.(LineAudit); ok {
			a.Line(ctx, by, l)
		} else if b.audit != nil {
			b.audit.Command(ctx, by, l.Action, err)
		}
		if t, ok := b.traffic.(AgentTraffic); ok && l.To != "" {
			t.Agent(ctx, by, l.To)
		}
	}
}

type auditedKey struct{}

// WithAudited marks ctx: someone up the stack writes the audit line of the
// call it belongs to (a listener for a call that changes something, a
// prompt, an MCP tool, a board, another machine), so the bus's Audit and
// Traffic, which read Audited, write none.
func WithAudited(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditedKey{}, true)
}

// Audited: ctx carries the WithAudited mark.
func Audited(ctx context.Context) bool {
	v, _ := ctx.Value(auditedKey{}).(bool)
	return v
}

type lockWaitKey struct{}

// WithLockWait caps how long Send waits under ctx for an agent another
// action holds (a prompt being typed, a restart). A caller whose context
// never ends (a board, Telegram, another machine) sets it, so its command
// is refused instead of waiting with no end.
func WithLockWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, lockWaitKey{}, d)
}

// lock takes the agent's lock, waiting no longer than ctx and its lock
// wait allow. A wait that gives up is apperrors.ErrAgentHeld, and the
// command doesn't run, then or later.
func (b *Bus) lock(ctx context.Context, id string) (unlock func(), err error) {
	return Lock(ctx, b.locks, id)
}

// Lock takes agent id's lock in locks as Send does: waiting no longer than
// ctx and its lock wait (WithLockWait) allow. A wait that gives up is
// apperrors.ErrAgentHeld and holds nothing.
func Lock(ctx context.Context, locks *agentlock.Locks, id string) (unlock func(), err error) {
	wait := ctx
	if d, ok := ctx.Value(lockWaitKey{}).(time.Duration); ok {
		var cancel context.CancelFunc
		wait, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	unlock, err = locks.LockContext(wait, id)
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", apperrors.ErrAgentHeld, err)
	}
	return unlock, nil
}

// Ask runs a query: the scope and surface check, then the handler. No
// lock and no traffic; the audit gets a line only for a refusal, since
// every refusal is audited.
func Ask[M Message, R any](ctx context.Context, b *Bus, m M) (r R, err error) {
	if err := check(m); err != nil {
		if b.audit != nil {
			b.audit.Command(ctx, m.By(), Action(m), err)
		}
		return r, err
	}
	return call[M, R](ctx, b, m)
}

// Check is the scope and surface check Send and Ask start with, on its
// own: a *RefusedError, or nil. It writes nothing. It is for a transport
// that refuses a caller before it reads the rest of what it was sent, as
// the web API refuses on the route before it reads the body; that
// transport audits the refusal in its own words, as a listener does.
// Send checks again.
func Check(m Message) error { return check(m) }

func check(m Message) error {
	by := m.By()
	if !by.Scope.Allows(m.Need()) {
		return &RefusedError{By: by, Need: m.Need()}
	}
	if m.Surface() == access.Local && by.Via != access.Local {
		return &RefusedError{By: by, Need: m.Need(), LocalOnly: true}
	}
	return nil
}

func call[M Message, R any](ctx context.Context, b *Bus, m M) (r R, err error) {
	b.mu.RLock()
	h, ok := b.handlers[reflect.TypeFor[M]()].(Handler[M, R])
	b.mu.RUnlock()
	if !ok {
		return r, fmt.Errorf("%w for %T", ErrNoHandler, m)
	}
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%s: panic: %v\n%s", Action(m), p, debug.Stack())
			err = ErrPanic
		}
	}()
	return h(ctx, m)
}

// Action is m's audit action: its Name, with the agent it names for {id},
// or the action it writes itself (Acted).
func Action(m Message) string {
	if a, ok := m.(Acted); ok {
		return a.Action()
	}
	if a, ok := m.(Aimed); ok {
		return strings.Replace(m.Name(), "{id}", a.Agent(), 1)
	}
	return m.Name()
}
