package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// WriteJSON answers code with v as JSON.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError answers code with {"error": msg}.
func WriteError(w http.ResponseWriter, code int, msg string) {
	WriteJSON(w, code, map[string]string{"error": msg})
}

// JSONBody is what WriteJSON writes, for an answer that is passed on
// before it is written.
func JSONBody(code int, v any) (int, []byte) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	return code, b.Bytes()
}

// ErrorBody is what WriteError writes.
func ErrorBody(code int, msg string) (int, []byte) {
	return JSONBody(code, map[string]string{"error": msg})
}

// Call is one of the API's calls for an agent (/v1/agents/{id}/<call>): it
// reads the body into its command or query, for by and the agent id (qid:
// a queue cancel's queued prompt), sends it on the bus and gives the
// answer. Its route on the listeners and a call another machine sent both
// run it.
type Call func(ctx context.Context, b *bus.Bus, by access.Caller, id, qid string, body io.Reader) Answer

// Answer is what a call answers: the HTTP status, the JSON body (nil:
// none) and the detail of its audit line.
type Answer struct {
	Code int
	Body any
	Note string
	// Quiet: a call that ran as asked writes no audit line (a part of a
	// handover's archive, an ask whether it is packed yet). Set from the
	// decoded command; an answer of 300 or more is written all the same.
	Quiet bool
}

// BadBody is the answer to a body the route can't take.
func BadBody(words string) Answer {
	return Answer{Code: http.StatusBadRequest, Body: map[string]string{"error": words}}
}

// Acted is the answer to a command that ran (204) or failed.
func Acted(err error) Answer {
	if err == nil {
		return Answer{Code: http.StatusNoContent}
	}
	return Answer{Code: StatusOf(err), Body: map[string]string{"error": err.Error()}}
}

// SendFor sends m on the bus and answers as Acted.
func SendFor[M bus.Message](ctx context.Context, b *bus.Bus, m M) Answer {
	_, err := bus.Send[M, agentsvc.Done](ctx, b, m)
	return Acted(err)
}

// Send runs a command for r and writes its answer.
func Send[M bus.Message](b *bus.Bus, w http.ResponseWriter, r *http.Request, m M) {
	_, err := bus.Send[M, agentsvc.Done](r.Context(), b, m)
	Act(w, err)
}

// Serve runs call as the route of r and writes its answer, with its
// audit detail.
func Serve(call Call, b *bus.Bus, w http.ResponseWriter, r *http.Request) {
	a := call(r.Context(), b, Caller(r), r.PathValue("id"), r.PathValue("qid"), r.Body)
	if a.Note != "" {
		Note(r, a.Note)
	}
	if a.Body == nil {
		w.WriteHeader(a.Code)
		return
	}
	WriteJSON(w, a.Code, a.Body)
}
