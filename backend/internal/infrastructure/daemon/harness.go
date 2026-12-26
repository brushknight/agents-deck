package daemon

import (
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"log"
	"os/exec"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/cmux"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/herdr"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/orca"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// A harness is an app that runs coding agents itself (Orca, herdr, cmux).
// Its watcher mirrors its agents onto the board with Agent.App set to the
// app's name; what you do on the deck goes back through the app, by its
// adapter of the terminal port. Adding one: docs/harnesses.md.

// appOf is the app an agent runs in, and the agent's handle there, if it
// runs in one. The handle comes from the agent's session part for that app.
func (d *Daemon) appOf(e sessions.Entry) (terminal.App, terminal.Handle, bool) {
	switch e.A.App {
	case "orca":
		return orca.Adapter{Client: d.orcaClient()}, e.OrcaSession.Handle(), true
	case "herdr":
		dial := func(socket string) herdr.AdapterClient { return d.herdrClient(socket) }
		return herdr.Adapter{Dial: dial}, e.HerdrSession.Handle(), true
	case "cmux":
		return cmux.Adapter{Client: d.cmuxClient(), Sessions: d.cmuxSessions, Denied: d.cmuxDenied},
			e.CmuxSession.Handle(), true
	}
	return nil, terminal.Handle{}, false
}

// tmuxTerm is the deck's own tmux server, where it starts agents.
func (d *Daemon) tmuxTerm() terminal.Terminal {
	if d.term != nil {
		return d.term
	}
	return tmux.Adapter{}
}

// tmuxHandle is an agent's session on the deck's tmux server.
func tmuxHandle(e sessions.Entry) terminal.Handle { return e.TmuxSession.Handle() }

// capture is the screen of an agent the deck runs, with back lines of history.
func (d *Daemon) capture(e sessions.Entry, back int) string {
	s, _ := d.tmuxTerm().Capture(tmuxHandle(e), back)
	return s
}

// asKeys names keys for the terminal port.
func asKeys(names []string) []terminal.Key {
	keys := make([]terminal.Key, len(names))
	for i, n := range names {
		keys[i] = terminal.Key(n)
	}
	return keys
}

// focusInApp shows the agent in its app, then brings the app (or the
// terminal the app runs in) forward.
func (d *Daemon) focusInApp(t terminal.App, h terminal.Handle, e sessions.Entry) error {
	d.Store.Update(e.A.ID, func(x *sessions.Entry) bool { was := x.A.Unseen; x.A.Unseen = false; return was })
	err := t.Focus(h)
	switch e.A.App {
	case "orca":
		if err != nil {
			return err
		}
		_ = d.orcaClient().Front()
		log.Printf("focus %s: orca terminal", e.A.ID)
	case "herdr":
		if err != nil {
			return err
		}
		return d.herdrRaise(e)
	case "cmux":
		if errors.Is(err, cmux.ErrDenied) {
			// Without socket access it can only bring cmux forward.
			_ = exec.Command("/usr/bin/open", "-b", "com.cmuxterm.app").Run()
		}
		if err != nil {
			return err
		}
		log.Printf("focus %s (cmux)", e.A.ID)
	}
	return err
}

// hideInApp keeps an agent an app runs off the board until it's active
// again; it keeps running in its app.
func (d *Daemon) hideInApp(e sessions.Entry) {
	switch e.A.App {
	case "orca":
		d.orcaHide(e)
	case "herdr":
		d.herdrHide(e)
	case "cmux":
		d.cmuxHide(e)
	}
}

// inApp: an agent mirrored from an app that runs it.
func inApp(e sessions.Entry) bool { return e.A.App != "" }

// answerInApp checks the answer against the agent's open prompt and types it
// through the app the agent runs in.
func (d *Daemon) answerInApp(t terminal.App, h terminal.Handle, id, promptID, key string) error {
	var e sessions.Entry
	var o model.Option
	text := key
	err := errors.New("")
	d.Store.Update(id, func(x *sessions.Entry) bool {
		if o, err = agent.CheckAnswer(x.A.Status, x.A.Waiting, promptID, key); err == nil {
			e = store.Copy(x)
			text = claude.ScreenFormKey(x, key) // "next" on a pick-any tab is Tab
			if text == "" {
				err = agent.ErrBadKey // typing nothing would answer nothing
			}
		}
		return false
	})
	if err != nil {
		return err
	}
	if err := t.Send(h, text); err != nil {
		return err
	}
	d.Store.Update(id, func(x *sessions.Entry) bool {
		// Until the app reports the next state: a "no" ends the turn, any
		// other answer (or a step of a question form) goes on with it.
		if claude.ActiveForm(x) != nil {
			x.Apply(agent.Working)
		} else {
			x.Apply(agent.AfterAnswer(o.Label, false))
		}
		x.A.Waiting = nil
		return true
	})
	log.Printf("answer %s (%s): %s", id, e.A.App, key)
	return nil
}

// source reads the deck's agents' transcripts (the sessions port).
func (d *Daemon) source() sessions.Source {
	if d.transcripts != nil {
		return d.transcripts
	}
	return claude.Source{}
}

// applyReport folds a source's report into e; no report changes nothing.
func applyReport(e *sessions.Entry, r sessions.Report) bool { return r != nil && r.Apply(e) }
