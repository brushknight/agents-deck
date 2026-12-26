// Package queue holds the API's calls for an agent's prompt queue: the
// list (GET /v1/agents/{id}/queue) and a cancel.
package queue

import (
	"context"
	"io"
	"net/http"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/queuelist"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// Calls are the queue's calls for an agent, by route.
var Calls = map[string]httpapi.Call{
	"GET /v1/agents/{id}/queue": func(ctx context.Context, b *bus.Bus, by access.Caller, id, _ string, _ io.Reader) httpapi.Answer {
		l, err := bus.Ask[queuelist.QueueListQuery, []queuesvc.Queued](ctx, b, queuelist.QueueListQuery{AgentID: id, Caller: by})
		if err != nil {
			return httpapi.Acted(err)
		}
		return httpapi.Answer{Code: http.StatusOK, Body: httpapi.QueueBody(l)}
	},
	"POST /v1/agents/{id}/queue/{qid}/cancel": func(ctx context.Context, b *bus.Bus, by access.Caller, id, qid string, _ io.Reader) httpapi.Answer {
		_, err := bus.Send[queuecancel.QueueCancelCommand, struct{}](ctx, b,
			queuecancel.QueueCancelCommand{AgentID: id, QueueID: qid, Caller: by})
		a := httpapi.Acted(err)
		if err == nil {
			a.Note = "cancelled " + qid
		}
		return a
	},
}
