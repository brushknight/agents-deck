package httpserver

import (
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// The callers each listener builds: this computer (the unix socket, the
// dashboard on 127.0.0.1) holds admin; a device holds its own scope
// (devices.Device.Caller).
var (
	LocalCaller = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	WebCaller   = access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)
)

// WithChecked notes the caller a listener checked: its name, the scope it
// holds and where it came in. The bus reads it; nothing parses it from a
// name.
func WithChecked(r *http.Request, by access.Caller) *http.Request { return httpapi.WithCaller(r, by) }

// Audit is how a listener logs its calls: Logs says whether a call with
// this method gets an audit line and traffic, Log writes them.
type Audit struct {
	Logs func(method string) bool
	Log  func(who, method, path string, code int, note string)
}

// Audited serves h as the caller by, the one the listener checked, and
// logs every request that changes something under by. The bus leaves a
// command's audit line and traffic to it, with the HTTP status.
func (a Audit) Audited(by access.Caller, h http.Handler) http.Handler {
	who := by.String()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = WithChecked(r, by) // the stash and the bus know who asks
		if !a.Logs(r.Method) {
			h.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(bus.WithAudited(r.Context()))
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		r, note := httpapi.WithNote(r) // a handler may add a detail (a queued prompt's id)
		h.ServeHTTP(sw, r)
		a.Log(who, r.Method, r.URL.Path, sw.code, *note)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// secureHeaders are on every answer of the dashboard and the network
// listener.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
