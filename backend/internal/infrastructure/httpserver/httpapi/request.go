package httpapi

import (
	"context"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

type callerKey struct{}

// WithCaller notes the caller a listener checked: its name, the scope it
// holds and where it came in. The bus reads it; nothing parses it from a
// name.
func WithCaller(r *http.Request, by access.Caller) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), callerKey{}, by))
}

// Caller is the caller the listener checked. A request no listener checked
// has no scope, so the bus refuses its commands.
func Caller(r *http.Request) access.Caller {
	by, _ := r.Context().Value(callerKey{}).(access.Caller)
	return by
}

type noteKey struct{}

// WithNote gives the request a place for a handler's audit detail.
func WithNote(r *http.Request) (*http.Request, *string) {
	note := new(string)
	return r.WithContext(context.WithValue(r.Context(), noteKey{}, note)), note
}

// Note adds a detail to the request's audit line (the queued prompt's id…).
func Note(r *http.Request, s string) {
	if p, ok := r.Context().Value(noteKey{}).(*string); ok {
		*p = s
	}
}

// WithAudited is bus.WithAudited: someone up the stack writes the audit
// line of the call ctx belongs to, so the bus writes none.
func WithAudited(ctx context.Context) context.Context { return bus.WithAudited(ctx) }

// Audited is bus.Audited.
func Audited(ctx context.Context) bool { return bus.Audited(ctx) }
