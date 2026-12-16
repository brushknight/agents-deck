package httpapi

import (
	"context"
	"net/http"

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

type auditedKey struct{}

// WithAudited marks ctx: someone up the stack writes the audit line of the
// call it belongs to (a listener for a call that changes something, a
// prompt, an MCP tool, a board, another machine), so the bus writes none.
func WithAudited(ctx context.Context) context.Context {
	return context.WithValue(ctx, auditedKey{}, true)
}

// Audited: ctx carries the WithAudited mark.
func Audited(ctx context.Context) bool {
	v, _ := ctx.Value(auditedKey{}).(bool)
	return v
}
