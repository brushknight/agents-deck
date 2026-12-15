package main

import (
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/queue"
)

// promptQueue opens the prompt queue and starts its worker.
// needs: demoMode, deckModel, srv
// sets: srv.Queue, deckModel.Queued
func (w *wiring) promptQueue() {
	demoMode, dm, srv := w.demoMode, w.deckModel, w.srv

	// Prompts queued for busy agents survive a restart (a demo keeps them in memory).
	queuePath := paths.PromptQueue()
	if *demoMode {
		queuePath = ""
	}
	srv.Queue = queue.Open(queuePath)
	dm.Queued = deck.QueuedFunc(srv.Queue.Agents)
	w.run("prompt queue", srv.RunQueue)
}
