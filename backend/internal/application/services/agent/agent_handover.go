package agent

import (
	"errors"
	"os"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// MoveCheck is an agent as a move to another machine reads it: only a
// Claude agent the deck started, with a session and a transcript, and
// a folder that is still there.
func (d *Lifecycle) MoveCheck(id string) (sessions.Entry, error) {
	e, ok := d.Store.Get(id)
	if !ok {
		return e, apperrors.ErrAgentNotFound
	}
	switch {
	case e.External:
		return e, apperrors.Refuse(422, "a session started outside the deck keeps running where it is: only agents the deck started move")
	case e.A.Tool != "claude" || e.Sim:
		return e, apperrors.Refuse(422, "only Claude agents move to another machine for now")
	case e.SessionID == "" || e.Transcript == "":
		return e, apperrors.Refuse(422, "this agent has no conversation yet: send it a prompt first")
	}
	if _, err := os.Stat(e.A.Cwd); err != nil {
		return e, errors.New("its folder no longer exists: " + e.A.Cwd)
	}
	return e, nil
}

// StopForMove stops agent id's Claude and waits for it to finish
// writing, as a handoff does; the agent stays ended and resumable, and
// marked as moving to machine to, so the board keeps it for the whole
// move (MoveEnded clears it).
func (d *Lifecycle) StopForMove(id, to string) error {
	e, err := d.MoveCheck(id)
	if err != nil {
		return err
	}
	if pid := d.Server.PanePID(e.TmuxName); pid > 0 {
		_ = d.Server.Kill(e.TmuxName)
		d.waitGone(pid, 10*time.Second)
	} else if e.TmuxName != "" {
		_ = d.Server.Kill(e.TmuxName)
	}
	d.Store.Update(id, func(x *sessions.Entry) bool {
		x.Apply(agent.Ended)
		x.A.Resumable = true
		x.MovingTo = to
		return true
	})
	return nil
}

// MoveEnded clears agent id's moving mark when its export ends. A move
// that didn't hand it over leaves it on the board as it was stopped,
// ended and resumable under the same id, for the whole time an ended
// agent stays (counted from now, not from when it was stopped).
func (d *Lifecycle) MoveEnded(id string, handed bool) {
	d.Store.Update(id, func(x *sessions.Entry) bool {
		if x.MovingTo == "" {
			return false
		}
		x.MovingTo = ""
		// Only an agent still ended gets its time on the board again; one
		// resumed meanwhile runs, and stays as it is.
		if !handed && x.A.Status == model.Exited {
			x.A.Resumable = true
			x.A.StatusSince = d.Now()
		}
		return true
	})
}
