package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/jobcancel"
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

func (a *Admin) listJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": a.jobs.book().List()})
}

func (a *Admin) getJob(w http.ResponseWriter, r *http.Request) {
	j, ok := a.jobs.get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "no such job (jobs are kept until the service restarts)")
		return
	}
	writeJSON(w, http.StatusOK, j)
}

// cancelJob: POST /admin/v1/jobs/{id}/cancel, the jobcancel command.
func (a *Admin) cancelJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := send[jobcancel.JobCancelCommand, struct{}](a, w, r, jobcancel.JobCancelCommand{Job: r.PathValue("id"), Caller: a.caller(r)}); ok {
		w.WriteHeader(http.StatusAccepted)
	}
}

// events: GET /admin/v1/events, Server-Sent Events. "job" carries a Job
// whenever one changes; "system" carries System every 10 seconds and after a
// job ends; "telegram" ({}) says the Telegram bridges changed. It is a stream of its own, not /v1/events: that one also goes to
// paired devices on the network and over Deck Link, and the management API
// never does.
func (a *Admin) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	ch, unsub := a.jobs.book().Subscribe()
	defer unsub()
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
	if !send("system", a.SystemNow()) {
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
			if j.State != JobRunning && !send("system", a.SystemNow()) {
				return
			}
		case <-tick.C:
			if !send("system", a.SystemNow()) {
				return
			}
		case <-tg:
			if !send("telegram", struct{}{}) {
				return
			}
		}
	}
}
