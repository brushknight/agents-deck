package daemon

import (
	"log"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/proc"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
)

// Restarting an agent quits its Claude session and resumes THE SAME
// conversation (claude --resume <its session id>) in the same tmux session
// and slot: the same deck id, title, folder, account and hat, and the same
// context, history and memory. The only point is that its connectors and
// tools load again (after an MCP server changed, say). It never starts a new
// conversation: without a session to resume it refuses before touching the
// agent, and if the resume fails, the agent stays ended with its session, so
// agentctl resume can try again.
//
// Every restart runs detached, after restartDelay, so the request answers
// first, even when an agent asks to restart itself.

// Timings and the tmux and process calls, variables so tests can replace them.
var (
	restartDelay  = time.Second      // the request answers before anything stops
	restartQuit   = 10 * time.Second // how long a clean /exit may take before the pane is killed
	restartGap    = 3 * time.Second  // between agents in a restart of every idle agent
	restartVerify = 20 * time.Second // how long the resumed Claude has to come up on its session

	rsPanePID = tmux.PanePID
	rsSend    = tmux.SendKeys
	rsKill    = tmux.Kill
	rsHas     = func(name string) bool { return tmux.Sessions()[name] }
	rsNew     = tmux.NewSession
	rsAlive   = proc.Alive
)

// restarts are the agents with a restart scheduled or running, and the last
// outcome per agent (for agentctl restart, which waits for it).
type restarts struct {
	mu   sync.Mutex
	ids  map[string]bool
	last map[string]model.RestartResult
}

func (r *restarts) claim(id string, res model.RestartResult) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ids == nil {
		r.ids, r.last = map[string]bool{}, map[string]model.RestartResult{}
	}
	if r.ids[id] {
		return false
	}
	r.ids[id], r.last[id] = true, res
	return true
}

func (r *restarts) done(res model.RestartResult) {
	r.mu.Lock()
	delete(r.ids, res.ID)
	if r.last != nil {
		r.last[res.ID] = res
	}
	r.mu.Unlock()
}

// RestartStatus is an agent's latest restart: restarting while it runs, then
// restarted or failed (and why). Result "" when it never restarted.
func (d *Daemon) RestartStatus(id string) model.RestartResult {
	d.restarting.mu.Lock()
	defer d.restarting.mu.Unlock()
	return d.restarting.last[id]
}

// check is whether an agent can be restarted now: "" or why not, with the
// result that goes with it (skipped, or failed when there is no session to
// resume).
func check(e store.Entry, force bool) (result, why string) {
	if why := agent.CanRestart(e.Restartable(), force, true); why != "" {
		if why == agent.NoSession {
			return model.RestartFailed, why
		}
		return model.RestartSkipped, why
	}
	if e.Transcript == "" {
		return model.RestartFailed, agent.NoSession
	}
	if _, err := os.Stat(e.Transcript); err != nil {
		return model.RestartFailed, agent.NoSession + " (its transcript is gone)"
	}
	return "", ""
}

// Restart schedules one agent's restart and answers at once: restarting,
// skipped, or failed when it has no session to resume. dry: only say what
// would happen. Nothing is touched unless the answer is restarting.
func (d *Daemon) Restart(id string, force, dry bool) model.RestartResult {
	e, ok := d.Store.Get(id)
	if !ok {
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}
	}
	res := model.RestartResult{ID: id, Title: agentTitle(e)}
	if r, why := check(e, force); r != "" {
		res.Result, res.Reason = r, why
		d.report(res)
		return res
	}
	if dry {
		res.Result = model.RestartWould
		return res
	}
	res.Result = model.RestartStarted
	if !d.restarting.claim(id, res) {
		res.Result, res.Reason = model.RestartSkipped, "a restart is already under way"
		return res
	}
	go func() {
		time.Sleep(restartDelay)
		d.finish(d.restartNow(id, force))
	}()
	return res
}

// RestartIdle restarts every idle agent the deck can restart, one at a time,
// restartGap apart; the rest are skipped (or failed: no session) with why.
// It answers at once. One agent failing never stops the others.
func (d *Daemon) RestartIdle(dry bool) []model.RestartResult {
	entries := d.Store.Entries()
	sort.Slice(entries, func(i, j int) bool { return entries[i].A.Slot < entries[j].A.Slot })
	var out []model.RestartResult
	var todo []string
	for _, e := range entries {
		res := model.RestartResult{ID: e.A.ID, Title: agentTitle(e)}
		if r, why := check(e, false); r != "" {
			res.Result, res.Reason = r, why
		} else if dry {
			res.Result = model.RestartWould
		} else if res.Result = model.RestartStarted; !d.restarting.claim(e.A.ID, res) {
			res.Result, res.Reason = model.RestartSkipped, "a restart is already under way"
		} else {
			todo = append(todo, e.A.ID)
		}
		out = append(out, res)
	}
	if len(todo) > 0 {
		go func() {
			time.Sleep(restartDelay)
			for i, id := range todo {
				if i > 0 {
					time.Sleep(restartGap)
				}
				// Still idle? It may have taken a prompt since.
				if e, ok := d.Store.Get(id); !ok {
					d.finish(model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"})
				} else if r, why := check(e, false); r != "" {
					d.finish(model.RestartResult{ID: id, Title: agentTitle(e), Result: r, Reason: why})
				} else {
					d.finish(d.restartNow(id, false))
				}
			}
		}()
	}
	return out
}

func (d *Daemon) finish(res model.RestartResult) {
	d.restarting.done(res)
	d.report(res)
}

// report logs and audits a restart's outcome.
func (d *Daemon) report(res model.RestartResult) {
	line := res.Result
	if res.Reason != "" {
		line += ": " + res.Reason
	}
	log.Printf("restart %s: %s", res.ID, line)
	if d.Audit != nil {
		d.Audit(res)
	}
}

// restartNow quits the agent's Claude and resumes its conversation in the
// same tmux session, then checks that it really came back on that session.
// A clean /exit first (Claude writes its transcript and runs its hooks);
// with force, or when it doesn't quit in time, the pane is killed, as a
// handoff does. There is exactly one way to start it again: --resume <the
// session id it had>.
func (d *Daemon) restartNow(id string, force bool) model.RestartResult {
	// The agent's lock is held from the check until Claude is started again,
	// so no prompt or answer is typed into the Claude that is quitting. The
	// wait for it to come back runs without it.
	unlock := d.agents.Lock(id)
	defer unlock()
	e, ok := d.Store.Get(id)
	if !ok {
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}
	}
	res := model.RestartResult{ID: id, Title: agentTitle(e)}
	if r, why := check(e, force); r != "" { // checked again before anything stops: it may have ended or gone busy
		res.Result, res.Reason = r, why
		return res
	}
	session, name := e.SessionID, e.TmuxName
	pid := rsPanePID(name)
	if pid > 0 && !force && e.A.Status != model.Exited {
		_ = rsSend(name, "/exit", "Enter")
		waitFor(func() bool { return !rsAlive(pid) && !rsHas(name) }, restartQuit)
	}
	if rsHas(name) {
		_ = rsKill(name)
		if pid > 0 {
			waitFor(func() bool { return !rsAlive(pid) }, restartQuit)
		}
	}
	started := time.Now().UTC()
	d.Store.Update(id, func(x *store.Entry) bool {
		x.SetStatus(model.Starting)
		x.Menu = false
		x.A.Lost = false
		x.A.StartedAt = started // the "still creating" grace period
		return true
	})
	if err := rsNew(name, e.A.Cwd, agentEnv(id), d.claudeArgv(explicitTitle(e), accountOf(e), []string{"--resume", session})); err != nil {
		return d.resumeFailed(id, session, "resume failed: "+err.Error())
	}
	unlock() // started: a prompt now waits for Claude's status, not for this lock
	// It came back on the same conversation? Claude quitting (a session it
	// can't resume) or reporting another session id is a failed resume.
	var why string
	waitFor(func() bool {
		x, ok := d.Store.Get(id)
		switch {
		case !ok:
			why = "the agent left the deck"
		case x.SessionID != session:
			why = "resume failed: Claude came up on another session"
		case !rsHas(name):
			why = "resume failed: Claude quit on --resume"
		case x.A.Status != model.Starting && x.A.Status != model.Exited:
			return true // up, on its session
		default:
			return false
		}
		return true
	}, restartVerify)
	if why == "" {
		if x, ok := d.Store.Get(id); ok && x.A.Status == model.Starting && !rsHas(name) {
			why = "resume failed: Claude quit on --resume"
		}
	}
	if why != "" {
		defer d.agents.Lock(id)() // the session it kills is the agent's
		return d.resumeFailed(id, session, why)
	}
	res.Result = model.RestartDone
	return res
}

// resumeFailed leaves the agent ended, on the session it had, so agentctl
// resume can try again; a session that came up anyway is stopped, never
// kept. Nothing new is started.
func (d *Daemon) resumeFailed(id, session, why string) model.RestartResult {
	e, _ := d.Store.Get(id)
	if e.TmuxName != "" && rsHas(e.TmuxName) {
		_ = rsKill(e.TmuxName)
	}
	d.Store.Update(id, func(x *store.Entry) bool {
		x.SessionID = session // a fresh session never replaces it
		x.SetStatus(model.Exited)
		x.A.Resumable = true
		return true
	})
	return model.RestartResult{ID: id, Title: agentTitle(e), Result: model.RestartFailed, Reason: why}
}

func waitFor(ok func() bool, limit time.Duration) {
	for end := time.Now().Add(limit); time.Now().Before(end); {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func agentTitle(e store.Entry) string {
	if e.A.Title != "" {
		return e.A.Title
	}
	if e.A.AITitle != "" {
		return e.A.AITitle
	}
	return e.A.Folder
}
