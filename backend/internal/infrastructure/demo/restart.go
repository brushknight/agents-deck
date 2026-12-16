package demo

import (
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A restart in the demo: the same rule as a real deck's (agent.CanRestart)
// and the same bookkeeping (services/agent.Restarts), then the agent ends,
// starts and is idle again in its slot, with the same id, so screens and
// agentctl restart see the whole flow. It only ever touches the demo's own
// simulated agents; no Claude runs.

// restartStep is each step's length, a variable so tests can shorten it.
var restartStep = time.Second

func (d *Demo) sleep(t time.Duration) {
	if d.Sleep != nil {
		d.Sleep(t)
		return
	}
	time.Sleep(t)
}

func titleOf(e sessions.Entry) string {
	if e.A.Title != "" {
		return e.A.Title
	}
	return e.A.Folder
}

// transcript is a demo agent's stand-in transcript, kept in memory
// (memory.Transcripts), never in a file: a restart appends to it and keeps
// its session, as a real resume continues the conversation.
func (d *Demo) transcript(id string) (session, name string, err error) {
	d.parts()
	d.St.Update(id, func(e *sessions.Entry) bool {
		if e.SessionID == "" {
			e.SessionID = store.NewUUID()
		}
		if e.Transcript == "" {
			e.Transcript = "demo-transcripts/" + e.A.ID + ".jsonl"
		}
		session, name = e.SessionID, e.Transcript
		return true
	})
	if !d.transcripts.Has(name) {
		err = d.transcripts.Append(name, map[string]string{"type": "user", "sessionId": session, "text": "made-up: the conversation so far"})
	}
	return session, name, err
}

// Transcript is what the demo agent's stand-in transcript holds, a line of
// JSON each ("" when it has none yet).
func (d *Demo) Transcript(id string) string {
	d.parts()
	e, ok := d.St.Get(id)
	if !ok || e.Transcript == "" {
		return ""
	}
	return d.transcripts.Read(e.Transcript)
}

// RestartStatus is a demo agent's latest restart (see Daemon.RestartStatus).
func (d *Demo) RestartStatus(id string) model.RestartResult { return d.restarts.Last(id) }

// Restart schedules one demo agent's restart: restarting, or skipped and why.
func (d *Demo) Restart(id string, force, dry bool) model.RestartResult {
	e, ok := d.St.Get(id)
	if !ok {
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}
	}
	res := model.RestartResult{ID: id, Title: titleOf(e)}
	switch why := agent.CanRestart(e.Restartable(), force, false); {
	case why != "":
		res.Result, res.Reason = model.RestartSkipped, why
	case dry:
		res.Result = model.RestartWould
	case !d.restarts.Claim(id, model.RestartResult{ID: id, Title: res.Title, Result: model.RestartStarted}):
		res.Result, res.Reason = model.RestartSkipped, "a restart is already under way"
	default:
		res.Result = model.RestartStarted
		go func() { d.restarts.Finish(d.restartSim(id, res)) }()
	}
	return res
}

// RestartIdle restarts every idle demo agent, one at a time.
func (d *Demo) RestartIdle(dry bool) []model.RestartResult {
	entries := d.St.Entries()
	sort.Slice(entries, func(i, j int) bool { return entries[i].A.Slot < entries[j].A.Slot })
	var out []model.RestartResult
	var todo []string
	for _, e := range entries {
		res := model.RestartResult{ID: e.A.ID, Title: titleOf(e)}
		switch why := agent.CanRestart(e.Restartable(), false, false); {
		case why != "":
			res.Result, res.Reason = model.RestartSkipped, why
		case dry:
			res.Result = model.RestartWould
		case !d.restarts.Claim(e.A.ID, model.RestartResult{ID: e.A.ID, Title: res.Title, Result: model.RestartStarted}):
			res.Result, res.Reason = model.RestartSkipped, "a restart is already under way"
		default:
			res.Result = model.RestartStarted
			todo = append(todo, e.A.ID)
		}
		out = append(out, res)
	}
	if len(todo) > 0 {
		byID := map[string]model.RestartResult{}
		for _, r := range out {
			byID[r.ID] = r
		}
		go func() {
			for _, id := range todo {
				d.restarts.Finish(d.restartSim(id, byID[id]))
			}
		}()
	}
	return out
}

// restartSim: ended, then starting (a new start time) on the SAME session
// and transcript, which gets one more line, then idle.
func (d *Demo) restartSim(id string, res model.RestartResult) model.RestartResult {
	session, name, err := d.transcript(id)
	if err != nil {
		res.Result, res.Reason = model.RestartFailed, err.Error()
		return res
	}
	d.sleep(restartStep)
	d.St.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Ended); return true })
	d.sleep(restartStep)
	d.St.Update(id, func(e *sessions.Entry) bool {
		e.Apply(agent.Launched)
		e.A.StartedAt = d.now()
		return true
	})
	if err := d.transcripts.Append(name, map[string]string{"type": "system", "sessionId": session, "text": "resumed by a restart"}); err != nil {
		res.Result, res.Reason = model.RestartFailed, err.Error()
		return res
	}
	d.sleep(restartStep)
	d.St.Update(id, func(e *sessions.Entry) bool { e.Apply(agent.Done); return true })
	res.Result = model.RestartDone
	return res
}
