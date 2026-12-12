package demo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/paths"
	"github.com/brushknight/agents-deck/backend/internal/store"
)

// A restart in the demo: the same rules as a real deck's, then the agent
// ends, starts and is idle again in its slot, with the same id, so screens
// and agentctl restart see the whole flow. It only ever touches the demo's
// own simulated agents; no Claude runs.

// restartStep is each step's length, a variable so tests can shorten it.
var restartStep = time.Second

func (d *Demo) claim(id string) bool {
	d.rmu.Lock()
	defer d.rmu.Unlock()
	if d.restarting == nil {
		d.restarting = map[string]bool{}
	}
	if d.restarting[id] {
		return false
	}
	d.restarting[id] = true
	return true
}

func (d *Demo) release(id string) {
	d.rmu.Lock()
	delete(d.restarting, id)
	d.rmu.Unlock()
}

func titleOf(e store.Entry) string {
	if e.A.Title != "" {
		return e.A.Title
	}
	return e.A.Folder
}

// transcript is a demo agent's stand-in transcript, in the demo's own data
// folder: a restart appends to it and keeps its session, as a real resume
// continues the conversation, so the end-to-end check can see it carry over.
func (d *Demo) transcript(id string) (session, path string, err error) {
	var fail error
	d.St.Update(id, func(e *store.Entry) bool {
		if e.SessionID == "" {
			e.SessionID = store.NewUUID()
		}
		if e.Transcript == "" {
			e.Transcript = filepath.Join(paths.Data(), "demo-transcripts", e.A.ID+".jsonl")
		}
		session, path = e.SessionID, e.Transcript
		return true
	})
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", "", err
	}
	if _, err := os.Stat(path); err != nil {
		fail = appendLine(path, map[string]string{"type": "user", "sessionId": session, "text": "made-up: the conversation so far"})
	}
	return session, path, fail
}

func appendLine(path string, v any) error {
	b, _ := json.Marshal(v)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// RestartStatus is a demo agent's latest restart (see Daemon.RestartStatus).
func (d *Demo) RestartStatus(id string) model.RestartResult {
	d.rmu.Lock()
	defer d.rmu.Unlock()
	return d.lastRestart[id]
}

func (d *Demo) setLast(res model.RestartResult) {
	d.rmu.Lock()
	if d.lastRestart == nil {
		d.lastRestart = map[string]model.RestartResult{}
	}
	d.lastRestart[res.ID] = res
	d.rmu.Unlock()
}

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
	case !d.claim(id):
		res.Result, res.Reason = model.RestartSkipped, "a restart is already under way"
	default:
		res.Result = model.RestartStarted
		d.setLast(res)
		go func() { d.setLast(d.restartSim(id, res)); d.release(id) }()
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
		case !d.claim(e.A.ID):
			res.Result, res.Reason = model.RestartSkipped, "a restart is already under way"
		default:
			res.Result = model.RestartStarted
			d.setLast(res)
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
				d.setLast(d.restartSim(id, byID[id]))
				d.release(id)
			}
		}()
	}
	return out
}

// restartSim: ended, then starting (a new start time) on the SAME session
// and transcript, which gets one more line, then idle.
func (d *Demo) restartSim(id string, res model.RestartResult) model.RestartResult {
	session, path, err := d.transcript(id)
	if err != nil {
		res.Result, res.Reason = model.RestartFailed, err.Error()
		return res
	}
	time.Sleep(restartStep)
	d.St.Update(id, func(e *store.Entry) bool { e.SetStatus(model.Exited); return true })
	time.Sleep(restartStep)
	d.St.Update(id, func(e *store.Entry) bool {
		e.SetStatus(model.Starting)
		e.A.StartedAt = time.Now().UTC()
		return true
	})
	if err := appendLine(path, map[string]string{"type": "system", "sessionId": session, "text": "resumed by a restart"}); err != nil {
		res.Result, res.Reason = model.RestartFailed, err.Error()
		return res
	}
	time.Sleep(restartStep)
	d.St.Update(id, func(e *store.Entry) bool { e.SetStatus(model.Idle); return true })
	res.Result = model.RestartDone
	return res
}
