package agent

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"
	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/launcher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Lifecycle is the life of an agent the deck runs on its own terminal
// server: start (agent_create.go), restart on its own conversation
// (restart.go), restore after the server or the computer went down
// (restore.go), resume once it ended, and hand over to another Claude
// account (agent_handoff.go). The daemon builds it over its store and its
// locks, with the tmux server, the login shell and Claude's accounts as the
// launcher ports.
type Lifecycle struct {
	Store *store.Store
	// Landing is the repositories handovers are landing in; FolderKey a
	// folder's key there (nil: the folder itself). No agent starts in one.
	Landing   *Landing
	FolderKey func(folder string) string
	// Locks are the agents' locks, shared with the bus and the daemon's
	// prompts: a restart holds the agent from its check until Claude is
	// started again.
	Locks    *agentlock.Locks
	Server   launcher.Server
	Commands launcher.Commands
	Accounts launcher.Accounts
	// State is the deck as the screens show it, other machines' agents
	// too: a new agent's title is kept apart from theirs.
	State func() model.State
	// Agentctl is this binary's path: a simulated agent runs in it.
	Agentctl string
	Now      func() time.Time // the clock
	// AutoRestore says whether agents lost with the server come back at
	// once (the restore setting is "auto"); nil: never.
	AutoRestore func() bool
	// Watched is the answer for an agent the deck doesn't run (a session
	// started by hand, a thread of another app): it can't be resumed here.
	Watched func(sessions.Entry) error
	// Audit records each restart's outcome (the audit log); nil: only the log.
	Audit func(model.RestartResult)

	restarting Restarts // agents with a restart scheduled or running

	mu              sync.Mutex
	lastAutoRestore time.Time
	restoreReq      chan struct{} // an auto-restore is due (AutoRestores runs it); under mu
}

// Resume restarts an exited Claude agent on its previous conversation, in the
// same slot.
func (d *Lifecycle) Resume(id string) error {
	e, ok := d.Store.Get(id)
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	if e.External {
		return d.Watched(e)
	}
	if e.A.Status != model.Exited {
		return errors.New("agent is still running")
	}
	if e.A.Tool != "claude" || e.SessionID == "" || e.Sim {
		return errors.New("only Claude sessions can be resumed")
	}
	if _, err := os.Stat(e.A.Cwd); err != nil {
		return errors.New("folder no longer exists: " + e.A.Cwd)
	}
	if err := d.landing(e.A.Cwd); err != nil {
		return err
	}
	if err := d.Server.Start(e.TmuxName, e.A.Cwd, d.Commands.Env(id), d.Commands.Claude(explicitTitle(e), d.Commands.AccountOf(e.Account, e.Transcript), []string{"--resume", e.SessionID})); err != nil {
		return err
	}
	d.Store.Update(id, func(e *sessions.Entry) bool {
		e.Apply(agent.Launched)
		e.Menu = false
		e.A.Lost = false
		e.A.StartedAt = d.Now().UTC() // restarts the "still creating" grace period
		return true
	})
	return nil
}

// Adopt marks restored agents whose tmux session is gone as exited (and
// lost, when the whole server is gone). A listing that failed says nothing
// about the sessions: Adopt then changes nothing, every agent keeps the
// status it was saved with, and it returns the error; call it again until
// it returns nil.
func (d *Lifecycle) Adopt() error {
	listed := d.Now().UTC()
	live, server, err := d.Server.List()
	if err != nil {
		return err
	}
	var lost []string
	d.Store.Each(func(e *sessions.Entry) bool {
		if e.External || e.A.StartedAt.After(listed) {
			return false // an agent started after the listing: it says nothing about its session
		}
		e.TranscriptTail.Reset() // rebuild totals from the transcript
		if !live[e.TmuxName] {
			// Alive when the daemon last saw it, gone now with no tmux server:
			// lost with the server or the machine (reboot), not quit.
			if e.A.Status != model.Exited && !server && !e.Sim {
				lost = append(lost, e.A.ID)
			}
			e.Apply(agent.Ended)
		}
		return true
	})
	d.MarkLostAsOf(lost, listed, "not running after the daemon started")
	return nil
}

// explicitTitle is the agent's title when the user chose it; "" lets
// Claude's own title show through.
func explicitTitle(e sessions.Entry) string {
	if e.TitleSet {
		return e.A.Title
	}
	return ""
}

// wait sleeps for d, or until ctx ends: false then.
func wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
