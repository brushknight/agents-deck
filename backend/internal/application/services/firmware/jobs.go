package firmware

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Job states.
const (
	JobRunning   = "running"
	JobDone      = "done"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// Job is a long task: flashing a board, updating one, installing an update.
// Jobs live in memory; the last 50 are kept.
type Job struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // flash | board-update | app-update
	State    string    `json:"state"`
	Percent  int       `json:"percent"`
	Stage    string    `json:"stage,omitempty"` // download | connect | erase | write | verify | reset | offer | install
	Message  string    `json:"message"`
	Error    string    `json:"error,omitempty"`
	BootHelp bool      `json:"bootHelp,omitempty"` // the board didn't answer: hold BOOT, press RST
	Port     string    `json:"port,omitempty"`     // the port's id
	Device   string    `json:"device,omitempty"`
	Board    string    `json:"board,omitempty"` // catalog board id
	Version  string    `json:"version,omitempty"`
	File     string    `json:"file,omitempty"`   // a firmware file picked on this computer, by name
	Source   string    `json:"source,omitempty"` // local: a build made on this computer (firmware-builds)
	Done     int64     `json:"done,omitempty"`   // bytes of the current stage
	Total    int64     `json:"total,omitempty"`  // its size
	Chip     string    `json:"chip,omitempty"`   // what answered in install mode
	Steps    []string  `json:"steps,omitempty"`  // finished steps, in words
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
}

// Progress changes a running job and tells everyone who follows the jobs.
type Progress = func(func(*Job))

// Run is a job's work: it reports through up and returns the job's outcome.
// It stops when ctx ends (the job was cancelled).
type Run func(ctx context.Context, up Progress) error

type jobRun struct {
	job    Job
	cancel context.CancelFunc
}

// Jobs keeps the jobs: each one's progress, the way to cancel it, and who
// follows them (the management API's event stream).
type Jobs struct {
	now  func() time.Time
	mu   sync.Mutex
	n    int
	all  map[string]*jobRun
	subs map[chan Job]bool
}

// NewJobs keeps jobs, reading the time from now.
func NewJobs(now func() time.Time) *Jobs {
	return &Jobs{now: now, all: map[string]*jobRun{}, subs: map[chan Job]bool{}}
}

// Start makes a job and runs fn in the background with a context that
// Cancel ends. fn reports through up and returns the job's outcome.
func (j *Jobs) Start(base Job, fn Run) Job {
	job, _ := j.StartUnless(nil, base, fn)
	return job
}

// StartUnless starts a job as Start does, unless a running job that match
// picks is there: then that job is the answer and nothing starts (false).
// Looking and starting are one step, so calls at the same time start one
// job. A nil match always starts.
func (j *Jobs) StartUnless(match func(Job) bool, base Job, fn Run) (Job, bool) {
	j.mu.Lock()
	if match != nil {
		for _, r := range j.all {
			if r.job.State == JobRunning && match(r.job) {
				cp := r.job
				j.mu.Unlock()
				return cp, false
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.n++
	base.ID = strconv.FormatInt(j.now().Unix()%100000, 36) + "-" + strconv.Itoa(j.n)
	base.State, base.Started = JobRunning, j.now().UTC()
	run := &jobRun{job: base, cancel: cancel}
	j.all[base.ID] = run
	j.trim()
	j.mu.Unlock()
	j.publish(base)
	up := func(fn func(*Job)) {
		j.mu.Lock()
		fn(&run.job)
		cp := run.job
		j.mu.Unlock()
		j.publish(cp)
	}
	go func() {
		defer cancel()
		err := fn(ctx, up)
		up(func(job *Job) {
			job.Finished = j.now().UTC()
			switch {
			case err == nil:
				job.State, job.Percent = JobDone, 100
			case ctx.Err() != nil:
				job.State, job.Error = JobCancelled, "stopped"
				job.Message = "Stopped. If the board stays dark, install again."
			default:
				job.State, job.Error = JobFailed, err.Error()
			}
		})
	}()
	return base, true
}

func (j *Jobs) trim() {
	if len(j.all) <= 50 {
		return
	}
	var old []*jobRun
	for _, r := range j.all {
		if r.job.State != JobRunning {
			old = append(old, r)
		}
	}
	sort.Slice(old, func(a, b int) bool { return old[a].job.Started.Before(old[b].job.Started) })
	for _, r := range old[:max(0, len(j.all)-50)] {
		delete(j.all, r.job.ID)
	}
}

// Get is the job with this id, while it is kept.
func (j *Jobs) Get(id string) (Job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.all[id]
	if !ok {
		return Job{}, false
	}
	return r.job, true
}

// List is every job kept, the newest first.
func (j *Jobs) List() []Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]Job, 0, len(j.all))
	for _, r := range j.all {
		out = append(out, r.job)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Started.After(out[b].Started) })
	return out
}

// Cancel ends a running job's context. It says false when there is no
// such job, or it isn't running.
func (j *Jobs) Cancel(id string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.all[id]
	if !ok || r.job.State != JobRunning {
		return false
	}
	r.cancel()
	return true
}

func (j *Jobs) publish(job Job) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for ch := range j.subs {
		select {
		case ch <- job:
		default: // a slow reader misses a step; the next one carries the state
		}
	}
}

// Subscribe follows every change to every job, until the returned
// function is called.
func (j *Jobs) Subscribe() (chan Job, func()) {
	ch := make(chan Job, 32)
	j.mu.Lock()
	j.subs[ch] = true
	j.mu.Unlock()
	return ch, func() {
		j.mu.Lock()
		delete(j.subs, ch)
		j.mu.Unlock()
	}
}

// Watchers is how many are following the jobs now (Subscribe, until
// they stop).
func (j *Jobs) Watchers() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.subs)
}

// Running is a running job that match picks, if one runs.
func (j *Jobs) Running(match func(Job) bool) (Job, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, r := range j.all {
		if r.job.State == JobRunning && match(r.job) {
			return r.job, true
		}
	}
	return Job{}, false
}
