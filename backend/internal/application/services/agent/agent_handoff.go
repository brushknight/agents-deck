package agent

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Handoff continues a Claude session in another account, for when one runs
// out of usage: the transcript is copied into the other account's folder and
// Claude resumes it there. An agent the deck started stops and comes back in
// the same tile; a session started by hand keeps running in its own terminal
// and the copy starts as a new agent. It returns the agent now running the
// conversation.
func (d *Lifecycle) Handoff(id, name string) (string, error) {
	to, ok := d.Accounts.Find(name)
	if !ok || !d.Accounts.InUse() {
		return "", fmt.Errorf("no account named %q", name)
	}
	e, ok := d.Store.Get(id)
	if !ok {
		return "", apperrors.ErrAgentNotFound
	}
	if e.A.Tool != "claude" || e.Sim || e.SessionID == "" {
		return "", errors.New("only Claude sessions can move to another account")
	}
	from := d.Commands.AccountOf(e.Account, e.Transcript)
	if d.Accounts.Same(from, to) {
		return "", fmt.Errorf("it already runs in %s", to.Name)
	}
	if e.Transcript == "" {
		return "", errors.New("this session has no transcript yet: send it a prompt first")
	}
	if _, err := os.Stat(e.A.Cwd); err != nil {
		return "", errors.New("folder no longer exists: " + e.A.Cwd)
	}
	if err := d.landing(e.A.Cwd); err != nil { // before anything stops or is copied
		return "", err
	}
	if e.External {
		path, err := d.Accounts.CopySession(e.Transcript, from, to)
		if err != nil {
			return "", err
		}
		newID, err := d.StartResumed(e.SessionID, e.A.Cwd, e.A.Title, e.A.AITitle, e.A.LastPrompt, to, path)
		if err == nil {
			log.Printf("handoff %s (watched) to %s: new agent %s", id, to.Name, newID)
		}
		return newID, err
	}

	// Stop it first, and wait for Claude to finish writing: its last lines
	// belong in the copy, and a late hook from it mustn't touch the new run.
	if pid := d.Server.PanePID(e.TmuxName); pid > 0 {
		_ = d.Server.Kill(e.TmuxName)
		d.waitGone(pid, 10*time.Second)
	} else {
		_ = d.Server.Kill(e.TmuxName)
	}
	path, err := d.Accounts.CopySession(e.Transcript, from, to)
	if err != nil {
		return "", err
	}
	d.Store.Update(id, func(x *sessions.Entry) bool {
		x.Account = to.Name
		x.Transcript = path
		x.TranscriptTail.Reset()
		x.Apply(agent.Launched)
		x.Menu = false
		x.A.Lost = false
		x.A.StartedAt = d.Now().UTC() // the "still creating" grace period
		return true
	})
	if err := d.Server.Start(e.TmuxName, e.A.Cwd, d.Commands.Env(id), d.Commands.Claude(explicitTitle(e), to, []string{"--resume", e.SessionID})); err != nil {
		return "", err
	}
	log.Printf("handoff %s from %s to %s", id, from.Name, to.Name)
	return id, nil
}

// waitGone waits until process pid has exited (or the time is up).
func (d *Lifecycle) waitGone(pid int, limit time.Duration) {
	for end := d.Now().Add(limit); d.Now().Before(end); {
		if !d.Server.Alive(pid) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// StartResumed puts a Claude session on the board as a new agent, resumed in
// account acc (transcript: where its transcript is in that account).
func (d *Lifecycle) StartResumed(sessionID, cwd, title, aiTitle, lastPrompt string, acc launcher.Account, transcript string) (string, error) {
	if err := d.landing(cwd); err != nil {
		return "", err
	}
	return d.startResumed(sessionID, cwd, title, aiTitle, lastPrompt, acc, transcript)
}

// StartArrived is StartResumed for the handover landing in cwd: the one
// start its own hold lets through.
func (d *Lifecycle) StartArrived(sessionID, cwd, title, aiTitle, lastPrompt string, acc launcher.Account, transcript string) (string, error) {
	return d.startResumed(sessionID, cwd, title, aiTitle, lastPrompt, acc, transcript)
}

func (d *Lifecycle) startResumed(sessionID, cwd, title, aiTitle, lastPrompt string, acc launcher.Account, transcript string) (string, error) {
	if title == "" {
		title = filepath.Base(cwd)
	}
	id := store.NewID()
	e := &sessions.Entry{Session: sessions.Tmux("a-" + id), SessionID: sessionID, Account: acc.Name, Transcript: transcript}
	e.A = model.Agent{ID: id, Title: d.uniqueTitle(title), AITitle: aiTitle, Tool: "claude", Status: model.Starting,
		Cwd: cwd, Folder: filepath.Base(cwd), LastPrompt: lastPrompt}
	d.Store.Add(e)
	if err := d.Server.Start(e.TmuxName, cwd, d.Commands.Env(id), d.Commands.Claude("", acc, []string{"--resume", sessionID})); err != nil {
		d.Store.Remove(id)
		return "", err
	}
	return id, nil
}
