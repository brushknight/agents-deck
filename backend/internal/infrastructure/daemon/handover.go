package daemon

import (
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/gitwork"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/sessionfiles"
)

// The daemon moves Claude agents between machines (controller.Mover).

// Leaving describes agent id for a move, changing nothing.
func (d *Daemon) Leaving(id string) (controller.Leaving, error) {
	e, err := d.lifecycle().MoveCheck(id)
	if err != nil {
		return controller.Leaving{}, err
	}
	acc := accounts.Account(d.lifecycle().Commands.AccountOf(e.Account, e.Transcript))
	return controller.Leaving{SessionID: e.SessionID, Transcript: e.Transcript, ProjectsDir: acc.ProjectsDir(),
		Cwd: e.A.Cwd, Title: e.A.Title, AITitle: e.A.AITitle, LastPrompt: e.A.LastPrompt}, nil
}

// StopForMove stops agent id's Claude for a move to machine to.
func (d *Daemon) StopForMove(id, to string) error { return d.lifecycle().StopForMove(id, to) }

// MoveEnded clears agent id's moving mark (Lifecycle.MoveEnded).
func (d *Daemon) MoveEnded(id string, handed bool) { d.lifecycle().MoveEnded(id, handed) }

// ArriveIn is the projects folder of the account a moved conversation goes in.
func (d *Daemon) ArriveIn(account string) (string, string, error) {
	l := d.lifecycle()
	acc := l.Accounts.Default()
	if account != "" {
		a, ok := l.Accounts.Find(account)
		if !ok {
			return "", "", errNoAccount(account)
		}
		acc = a
	}
	return accounts.Account(acc).ProjectsDir(), acc.Name, nil
}

// Arrive resumes a moved conversation here as a new agent.
func (d *Daemon) Arrive(a controller.Arriving) (string, error) {
	l := d.lifecycle()
	acc := l.Accounts.Default()
	if a.Account != "" {
		if x, ok := l.Accounts.Find(a.Account); ok {
			acc = x
		}
	}
	return l.StartArrived(a.SessionID, a.Cwd, a.Title, a.AITitle, a.LastPrompt, launcher.Account(acc), a.Transcript)
}

type errNoAccount string

func (e errNoAccount) Error() string { return "no Claude account named " + string(e) + " here" }

// StillEnded: agent id is here, ended, with no Claude running (it wasn't
// resumed or restarted since it was stopped for a move); else why not.
func (d *Daemon) StillEnded(id string) (bool, string) {
	e, ok := d.Store.Get(id)
	switch {
	case !ok:
		return false, "the agent was taken off this deck"
	case e.A.Status != model.Exited:
		return false, "the agent was resumed or restarted here"
	case e.TmuxName != "" && d.lifecycle().Server.PanePID(e.TmuxName) > 0:
		return false, "a Claude runs in the agent's terminal again"
	}
	return true, ""
}

// HasSession: an agent on this deck, in any state, holds session.
func (d *Daemon) HasSession(session string) bool {
	for _, e := range d.Store.Entries() {
		if e.SessionID == session {
			return true
		}
	}
	return false
}

// Busy: an agent of this deck that isn't ended works in folder's
// repository: folder, a folder above or below it in the same repository,
// or another worktree of it (one git common folder).
func (d *Daemon) Busy(folder string) bool {
	key := d.FolderKey(folder)
	for _, e := range d.Store.Entries() {
		if e.A.Status != model.Exited && e.A.Cwd != "" && d.FolderKey(e.A.Cwd) == key {
			return true
		}
	}
	return false
}

// Land holds folder's repository for a handover landing in it: no agent
// starts there until release (ok false: another handover holds it).
func (d *Daemon) Land(folder string) (release func(), ok bool) {
	return d.lifecycle().Landing.Hold(d.FolderKey(folder))
}

// FolderKey is folder's git common folder, or the folder resolved outside
// a repository.
func (d *Daemon) FolderKey(folder string) string {
	if c, ok := gitwork.CommonDir(folder); ok {
		return "git:" + c
	}
	if r, err := filepath.EvalSymlinks(folder); err == nil {
		return r
	}
	return filepath.Clean(folder)
}

// SweepMoves tidies every account's projects folder after a crash in the
// middle of a move (sessionfiles.Sweep).
// Only serve calls it, at its start.
func (d *Daemon) SweepMoves() {
	for _, a := range accounts.List() {
		sessionfiles.Sweep(a.ProjectsDir())
	}
}
