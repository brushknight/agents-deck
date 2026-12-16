package app

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

// What the app runs in the background, and how it stops.
//
// The modules don't start goroutines themselves: they hand them to r.run,
// and Run starts them all (r.start) once every module is wired, so no
// goroutine reads a field of the store or the server while a module still
// sets it. All of them stop on the one root context (r.ctx); the app's
// shutdown ends it, waits for them, runs the modules' own stops and saves
// the state last.

type job struct {
	name string
	fn   func(ctx context.Context)
}

// runner holds the root context, the goroutines the modules hand over and
// their stops.
type runner struct {
	ctx       context.Context
	cancel    context.CancelFunc
	errc      chan error
	jobs      []job
	listeners []job
	stops     []func()
	bg        sync.WaitGroup
	stopOnce  sync.Once
}

// begin makes the root context every goroutine of the app stops on. It is
// the one context.Background of the wiring (archtest holds that).
func (r *runner) begin() {
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.errc = make(chan error, 4)
}

// run hands fn to the app, to start with the others once wiring is done. A
// panic in fn is logged with its stack, and fn starts again a second later,
// until the root context ends. fn returns when ctx ends.
func (r *runner) run(name string, fn func(ctx context.Context)) {
	r.jobs = append(r.jobs, job{name, fn})
}

// listener hands a listener to the app, to start last. Its error stops the
// app; it returns nil once ctx ends.
func (r *runner) listener(name string, serve func(ctx context.Context) error) {
	r.listeners = append(r.listeners, job{name, func(ctx context.Context) {
		if err := serve(ctx); err != nil {
			select {
			case r.errc <- fmt.Errorf("%s: %w", name, err):
			default:
			}
		}
	}})
}

// onStop adds what a module undoes when the app stops, after its goroutines
// have ended and before the state is saved.
func (r *runner) onStop(f func()) { r.stops = append(r.stops, f) }

// start starts every goroutine the modules handed over, the listeners last.
func (r *runner) start() {
	for _, j := range r.jobs {
		r.bg.Add(1)
		go r.keep(j)
	}
	for _, l := range r.listeners {
		r.bg.Add(1)
		go func() { defer r.bg.Done(); l.fn(r.ctx) }()
	}
}

// keep runs j until it returns, starting it again after a panic.
func (r *runner) keep(j job) {
	defer r.bg.Done()
	for panicked(r.ctx, j) {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(restartAfterPanic):
		}
	}
}

var restartAfterPanic = time.Second

// panicked runs j once: true when it panicked (logged with its stack).
func panicked(ctx context.Context, j job) (p bool) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("%s: panic: %v (starting it again)\n%s", j.name, rec, debug.Stack())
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

// shutdown stops the app's work, once: stopping runs, the root context ends
// (listeners shut down, loops return), the Telegram bridges (stopTelegram)
// finish a delivery under way while every goroutine is waited for, both
// within stopWait; then the modules' stops run in reverse order, and save,
// which saves the state, runs last.
func (r *runner) shutdown(stopping, stopTelegram, save func()) {
	r.stopOnce.Do(func() {
		if stopping != nil {
			stopping()
		}
		if r.cancel != nil {
			r.cancel()
		}
		done := make(chan struct{})
		go func() {
			if stopTelegram != nil {
				stopTelegram()
			}
			r.bg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(stopWait):
			log.Printf("stopping: some background work didn't end within %s", stopWait)
		}
		for i := len(r.stops) - 1; i >= 0; i-- {
			r.stops[i]()
		}
		save()
	})
}
