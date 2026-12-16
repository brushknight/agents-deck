package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/jobcancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/eventswatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/jobget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/joblist"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/systemget"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
)

// Jobs are the firmware service's (services/firmware): a flash, a board
// update, an app update or a Bluetooth add, with its progress and cancel.
type Job = fwsvc.Job

// Job states.
const (
	JobRunning   = fwsvc.JobRunning
	JobDone      = fwsvc.JobDone
	JobFailed    = fwsvc.JobFailed
	JobCancelled = fwsvc.JobCancelled
)

// jobBook is the jobs the firmware service keeps, made at first use.
type jobBook struct {
	once sync.Once
	b    *fwsvc.Jobs
}

func (j *jobBook) book() *fwsvc.Jobs {
	j.once.Do(func() { j.b = fwsvc.NewJobs(time.Now) })
	return j.b
}

// start makes a job and runs fn in the background with a context that
// cancel ends. fn reports through up and returns the job's outcome.
func (j *jobBook) start(base Job, fn fwsvc.Run) Job { return j.book().Start(base, fn) }

func (j *jobBook) get(id string) (Job, bool) { return j.book().Get(id) }

// running is the job of this kind on this port or device, if one runs.
func (j *jobBook) running(match func(Job) bool) (Job, bool) { return j.book().Running(match) }

// ---- HTTP -------------------------------------------------------------------------

// listJobs: GET /admin/v1/jobs, every job kept, the newest first.
func (a *Admin) listJobs(w http.ResponseWriter, r *http.Request) {
	if l, ok := ask[joblist.JobListQuery, fwsvc.JobList](a, w, r, joblist.JobListQuery{Caller: a.caller(r)}); ok {
		writeJSON(w, http.StatusOK, l)
	}
}

// getJob: GET /admin/v1/jobs/{id}, one job with its progress.
func (a *Admin) getJob(w http.ResponseWriter, r *http.Request) {
	if j, ok := ask[jobget.JobGetQuery, Job](a, w, r, jobget.JobGetQuery{Job: r.PathValue("id"), Caller: a.caller(r)}); ok {
		writeJSON(w, http.StatusOK, j)
	}
}

// cancelJob: POST /admin/v1/jobs/{id}/cancel, the jobcancel command.
func (a *Admin) cancelJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := send[jobcancel.JobCancelCommand, struct{}](a, w, r, jobcancel.JobCancelCommand{Job: r.PathValue("id"), Caller: a.caller(r)}); ok {
		w.WriteHeader(http.StatusAccepted)
	}
}

// events: GET /admin/v1/events, Server-Sent Events. "job" carries a Job
// whenever one changes; "system" carries System every 10 seconds and after a
// job ends; "telegram" ({}) says the Telegram bridges changed. It is a
// stream of its own, not /v1/events: that one also goes to paired devices on
// the network and over Deck Link, and the management API never does. The
// caller the listener checked is let in once, by the eventswatch query,
// before the stream starts; the status line is asked as that caller.
func (a *Admin) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	by := a.caller(r)
	watch, ok := ask[eventswatch.EventsWatchQuery, fwsvc.Watching](a, w, r, eventswatch.EventsWatchQuery{Caller: by})
	if !ok {
		return
	}
	defer watch.Stop()
	ch := watch.Jobs
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	tg, tgUnsub := a.telegramSubscribe()
	defer tgUnsub()
	rc := http.NewResponseController(w)
	send := func(event string, v any) bool {
		b, _ := json.Marshal(v)
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	// system sends the status line, asked as the caller the stream was let
	// in for; it ends the stream if the query fails.
	system := func() bool {
		st, err := bus.Ask[systemget.SystemGetQuery, System](r.Context(), a.queries(), systemget.SystemGetQuery{Caller: by})
		return err == nil && send("system", st)
	}
	if !system() {
		return
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case j := <-ch:
			if !send("job", j) {
				return
			}
			if j.State != JobRunning && !system() {
				return
			}
		case <-tick.C:
			if !system() {
				return
			}
		case <-tg:
			if !send("telegram", struct{}{}) {
				return
			}
		}
	}
}
