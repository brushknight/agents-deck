package machine

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Remote is what sending a call on to another machine's agent needs from
// the deck. The machine service decides; these say what it decided.
type Remote struct {
	// Agent is the agent a call's path is for when it is another
	// machine's (<id>@<tag>, in a workspace), and the call (rest, as
	// "prompt"); ok false for every other path.
	Agent func(path string) (id, rest string, ok bool)
	// MayEdit runs the edit rule here, for by, before a rank or project
	// change for another machine's agent goes there (rest is the call, as
	// "rank"): 0 and nil when the call may go on, else the status and why
	// not. body reads the call's body, and only for a rank.
	MayEdit func(by access.Caller, method, id, rest string, body func() []byte) (int, error)
	// Forward sends the call to that machine as the same call on its own
	// id, for by, and gives the status and body to answer with: that
	// machine's answer, or 202 and the call's place in the outbox. It
	// writes the forward's audit line. body reads the call's body.
	Forward func(ctx context.Context, by access.Caller, method, path, id string, body func() ([]byte, error)) (int, []byte)
}

// Forwarding serves a call for another machine's agent (/v1/agents/<id>@<tag>/…)
// by sending it there, and every other call with next. The caller's own
// scope was checked already, by the listener.
func Forwarding(next http.Handler, rm Remote) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, rest, ok := rm.Agent(r.URL.Path)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if !mayEdit(w, r, rm, id, rest) {
			return
		}
		forward(w, r, rm, id)
	})
}

// mayEdit runs the edit rule before a rank or project change goes to the
// other machine: that machine sees the call as this machine's, not the
// agent's. It says false when it answered already. The body it reads (a
// rank's, up to 1 KB) is put back for the call.
func mayEdit(w http.ResponseWriter, r *http.Request, rm Remote, id, rest string) bool {
	code, err := rm.MayEdit(httpapi.Caller(r), r.Method, id, rest, func() []byte {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return raw
	})
	if err != nil {
		httpapi.WriteError(w, code, err.Error())
		return false
	}
	return true
}

// forward sends the call (its body up to 1 MB) and answers with what came
// back: the answer as if the agent were here, or 202 {"waiting": machine,
// "position": n, "key"} when it waits in the outbox.
func forward(w http.ResponseWriter, r *http.Request, rm Remote, id string) {
	code, out := rm.Forward(r.Context(), httpapi.Caller(r), r.Method, r.URL.Path, id, func() ([]byte, error) {
		return io.ReadAll(io.LimitReader(r.Body, 1<<20))
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if len(out) > 0 {
		_, _ = w.Write(out)
	}
}
