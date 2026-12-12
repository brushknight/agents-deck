package main

import (
	"context"

	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/queue"
)

// promptQueue opens the prompt queue and starts its worker.
// needs: demoMode, st, srv
// sets: srv.Queue, st.Queued
func (w *wiring) promptQueue() {
	demoMode, st, srv := w.demoMode, w.st, w.srv

	// Prompts queued for busy agents survive a restart (a demo keeps them in memory).
	queuePath := paths.PromptQueue()
	if *demoMode {
		queuePath = ""
	}
	srv.Queue = queue.Open(queuePath)
	st.Queued = srv.Queue.Agents
	go srv.RunQueue(context.Background())
}
