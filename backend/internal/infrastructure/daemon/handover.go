package daemon

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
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

// StopForMove stops agent id's Claude for a move.
func (d *Daemon) StopForMove(id string) error { return d.lifecycle().StopForMove(id) }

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
	return l.StartResumed(a.SessionID, a.Cwd, a.Title, a.AITitle, a.LastPrompt, launcher.Account(acc), a.Transcript)
}

type errNoAccount string

func (e errNoAccount) Error() string { return "no Claude account named " + string(e) + " here" }
