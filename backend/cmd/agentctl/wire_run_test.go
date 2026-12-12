package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A background job that panics is logged with its stack and starts again;
// all of them end with the root context, and the stops run before the end.
func TestJobsRecoverAndStop(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	old := restartAfterPanic
	restartAfterPanic = 10 * time.Millisecond
	t.Cleanup(func() { restartAfterPanic = old })

	w := &wiring{}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	var runs, quiet atomic.Int32
	w.run("flaky", func(ctx context.Context) {
		if runs.Add(1) < 3 {
			panic("made-up failure")
		}
		<-ctx.Done()
	})
	w.run("quiet", func(ctx context.Context) { quiet.Add(1); <-ctx.Done() })
	var order []string
	w.onStop(func() { order = append(order, "first") })
	w.onStop(func() { order = append(order, "second") })
	w.start()
	for i := 0; runs.Load() < 3; i++ {
		if i == 200 {
			t.Fatalf("flaky ran %d times", runs.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	w.shutdown()
	w.shutdown() // once
	if quiet.Load() != 1 || strings.Join(order, " ") != "second first" {
		t.Errorf("quiet ran %d times, stops %v", quiet.Load(), order)
	}
	if n := strings.Count(logs.String(), "flaky: panic: made-up failure (starting it again)"); n != 2 {
		t.Errorf("%d panics logged:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "goroutine") {
		t.Error("no stack logged")
	}
}
