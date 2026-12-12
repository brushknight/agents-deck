package main

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

// What serve runs in the background, and how it stops.
//
// The areas don't start goroutines themselves: they hand them to w.run, and
// serve starts them all (w.start) once every area is wired, so no goroutine
// reads a field of the store or the server while an area still sets it. All
// of them stop on the one root context (w.ctx); w.shutdown ends it, waits
// for them, runs the areas' own stops and saves the state last.

// begin makes the root context every goroutine of serve stops on. It is
// the one context.Background of the wiring (archtest holds that).
func (w *wiring) begin() {
	w.ctx, w.cancel = context.WithCancel(context.Background())
	w.errc = make(chan error, 4)
}

type job struct {
	name string
	fn   func(ctx context.Context)
}

// run hands fn to serve, to start with the others once wiring is done. A
// panic in fn is logged with its stack, and fn starts again a second later,
// until the root context ends. fn returns when ctx ends.
func (w *wiring) run(name string, fn func(ctx context.Context)) {
	w.jobs = append(w.jobs, job{name, fn})
}

// listener hands a listener to serve, to start last. Its error stops serve;
// it returns nil once ctx ends.
func (w *wiring) listener(name string, serve func(ctx context.Context) error) {
	w.listeners = append(w.listeners, job{name, func(ctx context.Context) {
		if err := serve(ctx); err != nil {
			select {
			case w.errc <- fmt.Errorf("%s: %w", name, err):
			default:
			}
		}
	}})
}

// onStop adds what an area undoes when serve stops, after its goroutines
// have ended and before the state is saved.
func (w *wiring) onStop(f func()) { w.stops = append(w.stops, f) }

// start starts every goroutine the areas handed over, the listeners last.
func (w *wiring) start() {
	for _, j := range w.jobs {
		w.bg.Add(1)
		go w.keep(j)
	}
	for _, l := range w.listeners {
		w.bg.Add(1)
		go func() { defer w.bg.Done(); l.fn(w.ctx) }()
	}
}

// keep runs j until it returns, starting it again after a panic.
func (w *wiring) keep(j job) {
	defer w.bg.Done()
	for panicked(w.ctx, j) {
		select {
		case <-w.ctx.Done():
			return
		case <-time.After(restartAfterPanic):
		}
	}
}

var restartAfterPanic = time.Second

// panicked runs j once: true when it panicked (logged with its stack).
func panicked(ctx context.Context, j job) (p bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("%s: panic: %v (starting it again)\n%s", j.name, r, debug.Stack())
			p = true
		}
	}()
	j.fn(ctx)
	return false
}

// stopWait bounds the wait of a stop for the Telegram bridges and the
// background work together, so a whole stop stays well under launchd's
// 20 s before it kills the service.
var stopWait = 15 * time.Second

// stopping is called as a stop begins (tests hold the stop there).
var stopping = func() {}

// shutdown stops serve's work, once: the root context ends (listeners shut
// down, loops return), the Telegram bridges finish a delivery under way
// while every goroutine is waited for, both within stopWait; then the
// areas' stops run in reverse order, and the state is saved last.
func (w *wiring) shutdown() {
	w.stopOnce.Do(func() {
		stopping()
		if w.cancel != nil {
			w.cancel()
		}
		done := make(chan struct{})
		go func() {
			if w.stopTelegram != nil {
				w.stopTelegram()
			}
			w.bg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(stopWait):
			log.Printf("stopping: some background work didn't end within %s", stopWait)
		}
		for i := len(w.stops) - 1; i >= 0; i-- {
			w.stops[i]()
		}
		if w.st != nil {
			w.st.Flush()
		}
		if w.petBook != nil {
			_ = w.petBook.Save()
		}
	})
}

// running holds the fields of wiring that the above use.
type running struct {
	ctx       context.Context
	cancel    context.CancelFunc
	errc      chan error
	jobs      []job
	listeners []job
	stops     []func()
	bg        sync.WaitGroup
	stopOnce  sync.Once
}
