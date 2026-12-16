package app

import (
	"github.com/brushknight/agents-deck/backend/internal/application/queue"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// QueueDeps is what the prompt queue needs.
type QueueDeps struct {
	Demo   bool
	Deck   *deck.Model
	Server *server.Server
}

// QueueModule is the prompt queue: Server.Queue, and the deck's queue
// counts (Deck.Queued).
type QueueModule struct {
	Queue *queue.Queue
}

// NewQueueModule opens the prompt queue and hands over its worker.
func NewQueueModule(r *runner, d QueueDeps) *QueueModule {
	// Prompts queued for busy agents survive a restart (a demo keeps them in memory).
	queuePath := paths.PromptQueue()
	if d.Demo {
		queuePath = ""
	}
	srv := d.Server
	srv.Queue = queue.Open(queuePath, filestore.JSON{})
	d.Deck.Queued = deck.QueuedFunc(srv.Queue.Agents)
	r.run("prompt queue", srv.RunQueue)
	return &QueueModule{Queue: srv.Queue}
}

func (a *App) wireQueue() {
	a.queue = NewQueueModule(&a.runner, QueueDeps{Demo: a.cfg.Demo, Deck: a.agents.Deck, Server: a.web.Server})
}
