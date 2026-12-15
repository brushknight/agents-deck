package daemon

import (
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"log"
	"os/exec"
	"regexp"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/claude"
	"github.com/brushknight/agents-deck/backend/internal/cmux"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/herdr"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/orca"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/tmux"
)

// A harness is an app that runs coding agents itself (Orca, herdr, cmux).
// Its watcher mirrors its agents onto the board with Agent.App set to the
// app's name; what you do on the deck goes back through the app, by its
// adapter of the terminal port. Adding one: docs/harnesses.md.

// appOf is the app an agent runs in, and the agent's handle there, if it
// runs in one. The handle comes from the agent's session part for that app.
func (d *Daemon) appOf(e store.Entry) (terminal.App, terminal.Handle, bool) {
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
func tmuxHandle(e store.Entry) terminal.Handle { return e.TmuxSession.Handle() }

// capture is the screen of an agent the deck runs, with back lines of history.
func (d *Daemon) capture(e store.Entry, back int) string {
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
func (d *Daemon) focusInApp(t terminal.App, h terminal.Handle, e store.Entry) error {
	d.Store.Update(e.A.ID, func(x *store.Entry) bool { was := x.A.Unseen; x.A.Unseen = false; return was })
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
func (d *Daemon) hideInApp(e store.Entry) {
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
func inApp(e store.Entry) bool { return e.A.App != "" }

// answerInApp checks the answer against the agent's open prompt and types it
// through the app the agent runs in.
func (d *Daemon) answerInApp(t terminal.App, h terminal.Handle, id, promptID, key string) error {
	var e store.Entry
	text := key
	err := errors.New("")
	d.Store.Update(id, func(x *store.Entry) bool {
		if _, err = agent.CheckAnswer(x.A.Status, x.A.Waiting, promptID, key); err == nil {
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
	d.Store.Update(id, func(x *store.Entry) bool {
		x.Apply(agent.Working) // until the app reports the next state
		x.A.Waiting = nil
		return true
	})
	log.Printf("answer %s (%s): %s", id, e.A.App, key)
	return nil
}

// screenPrompt builds what an agent in app (herdr, cmux) is asking from its
// screen: the dialog's question and options, and the tool call it waits on
// when the transcript already has it.
func screenPrompt(e *store.Entry, tool, screen, app string) *model.Prompt {
	if p := claude.ScreenFormPrompt(e, screen); p != nil {
		p.Context += " · in " + app // a question form: its tab on screen
		return p
	}
	title, detail := screenQuestion(screen)
	p := &model.Prompt{ID: e.NextPromptID(), Kind: "input", Title: "needs you", Context: "answer it in " + app}
	if tool != "" {
		p = claude.PromptFor(e, tool, orcaToolInput(tool, ""))
		p.Context = strings.TrimSuffix(p.Context, " · Orca") + " · in " + app
	}
	if title != "" {
		p.Title, p.Detail = strings.ToLower(clipText(title, 200)), detail
	}
	if opts := claude.ParseOptions(screen); len(opts) >= 2 {
		p.Options = opts
		if p.Kind == "input" {
			p.Kind = "question"
		}
	} else if p.Kind == "question" && len(p.Options) == 0 {
		p.Kind = "input"
	}
	return p
}

var (
	firstOptionRe = regexp.MustCompile(`^[\s│|]*(?:[❯›>]\s*)?1[.)]\s+\S`)
	ruleRe        = regexp.MustCompile(`^\s*[─━-]{8,}\s*$`)
)

// screenQuestion reads a Claude Code dialog off the screen: the lines
// between the rule it starts with and its first option. title is the last of
// them (the question), detail the ones above it.
func screenQuestion(screen string) (title, detail string) {
	lines := strings.Split(screen, "\n")
	end := -1
	for i, l := range lines {
		if firstOptionRe.MatchString(l) {
			end = i
		}
	}
	if end < 0 {
		return "", ""
	}
	start := end - 8
	for i := end - 1; i >= 0 && i >= end-12; i-- {
		if ruleRe.MatchString(lines[i]) {
			start = i + 1
			break
		}
	}
	var keep []string
	for _, l := range lines[max(start, 0):end] {
		if t := strings.TrimSpace(strings.Trim(l, " │|╭╮╰╯☐☒✔")); t != "" {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		return "", ""
	}
	return keep[len(keep)-1], clipText(strings.Join(keep[:len(keep)-1], "\n"), 2000)
}

// source reads the deck's agents' transcripts (the sessions port).
func (d *Daemon) source() sessions.Source {
	if d.transcripts != nil {
		return d.transcripts
	}
	return claude.Source{}
}

// applyReport folds a source's report into e; no report changes nothing.
func applyReport(e *store.Entry, r sessions.Report) bool { return r != nil && r.Apply(e) }
