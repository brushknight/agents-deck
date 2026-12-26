package local

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/attach"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// AttachUpgrade is the Upgrade header POST /local/attach takes.
const AttachUpgrade = "deck-attach"

// attachRoutes: agentctl attach <id>@<tag>, an agent of another machine
// shown in this terminal. POST /local/attach?agent=&mode=view|type&cols=&rows=
// with "Upgrade: deck-attach": this machine opens the stream to the
// agent's machine over the node link (node.Attach) as this computer's
// caller, then the connection becomes the stream (101) and the service
// passes its frames on both ways (node.AttachStream.Relay). A stream that
// doesn't open is answered as an error, with the other machine's status and
// words. Only the unix socket serves it: a stream is never asked for from
// the network, so one never goes on to a third machine.
func attachRoutes(mux *http.ServeMux, deps func() Deps) {
	mux.HandleFunc("POST /local/attach", func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if d.Node == nil {
			httpapi.WriteError(w, http.StatusNotImplemented, "this machine isn't in a workspace: it has no other machine's agents to attach to")
			return
		}
		if !strings.EqualFold(r.Header.Get("Upgrade"), AttachUpgrade) {
			httpapi.WriteError(w, http.StatusBadRequest, "send Upgrade: "+AttachUpgrade)
			return
		}
		q := r.URL.Query()
		mode, ok := rule.ParseMode(q.Get("mode"))
		if !ok {
			httpapi.WriteError(w, http.StatusBadRequest, "mode must be view or type")
			return
		}
		cols, _ := strconv.Atoi(q.Get("cols"))
		rows, _ := strconv.Atoi(q.Get("rows"))
		agent := q.Get("agent")
		s, err := d.Node.Attach(r.Context(), node.AttachTo{Agent: agent, Mode: mode, Cols: cols, Rows: rows, By: d.Caller})
		entry := devices.AuditEntry{Device: d.Caller.String(), Action: "forward attach " + agent}
		var ae *node.AttachError
		switch {
		case errors.As(err, &ae):
			entry.Status, entry.Detail = ae.Code, string(mode)+": not opened: "+ae.Msg
			d.Audit.Log(entry)
			httpapi.WriteError(w, ae.Code, ae.Msg)
			return
		case err != nil:
			httpapi.WriteError(w, http.StatusBadGateway, err.Error())
			return
		}
		entry.Status, entry.Detail = http.StatusOK, string(mode)+": opened on "+s.Machine
		d.Audit.Log(entry)
		defer s.Close()
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Time{}) // the socket's header timeouts no longer apply
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + AttachUpgrade + "\r\nConnection: Upgrade\r\n\r\n")
		if rw.Flush() != nil {
			return
		}
		start := time.Now()
		why := s.Relay(r.Context(), rw.Reader, rw.Writer, func() { _ = rw.Flush() })
		entry.Detail = string(mode) + ": ended after " + time.Since(start).Round(time.Second).String() + ": " + why
		d.Audit.Log(entry)
	})
}
