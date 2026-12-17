package daemon

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

// Timings of sending a prompt, variables so tests can shorten them.
var (
	// afterInterrupt: how long Esc takes to stop a turn before the prompt is typed.
	afterInterrupt = 700 * time.Millisecond
	// beforeEnter: how long a paste takes to land before Enter submits it.
	beforeEnter = 300 * time.Millisecond
	// A Claude agent whose session started less than settleAfter ago may not
	// take typing yet: Claude Code runs its SessionStart hook (idle) before
	// it has drawn its input box, most of all right after you trust a
	// folder, and a paste then is lost. Such a prompt waits until the screen
	// has stayed still for settleStill, settleMax at most (Settle), and the
	// queue worker leaves it until settleAfter has passed (Settling).
	settleAfter = 3 * time.Second
	settleStill = time.Second
	settleMax   = 8 * time.Second
)

// Prompt types text into the agent's session and presses Enter, as if you
// typed it there: agents the deck runs in tmux and agents in an app that
// runs them (herdr, cmux, Orca). A session started by hand in another
// terminal can't be typed into. With interrupt, a working agent (or one
// waiting on a question) gets Esc first.
func (d *Daemon) Prompt(id, text string, interrupt bool) error {
	if !interrupt {
		d.Settle(id)
	}
	unlock := d.agents.Lock(id)
	err := d.prompt(id, text, interrupt, false)
	unlock()
	return d.stampActive(id, err)
}

// PromptClean is Prompt for an agent whose input box may hold text the
// queue pasted without Enter (a crash or a failed send): it empties lines
// lines of the box first, so the prompt isn't typed onto what is there. An
// app whose terminal can't clear a line (herdr, cmux) gets the prompt as
// Prompt types it.
func (d *Daemon) PromptClean(id, text string, lines int) error {
	d.Settle(id)
	unlock := d.agents.Lock(id)
	err := d.promptHow(id, text, false, false, max(lines, 1))
	unlock()
	return d.stampActive(id, err)
}

// PromptCleanHeld is PromptClean for a caller that holds the agent's lock
// already (the queue worker), so it doesn't wait on it.
func (d *Daemon) PromptCleanHeld(id, text string, lines int) error {
	return d.stampActive(id, d.promptHow(id, text, false, false, max(lines, 1)))
}

// Type types the prompt in now, also while the agent works: the tool's own
// queue takes it, as when you type ahead in its chat. An agent asking a
// question refuses it (the text would answer the question).
func (d *Daemon) Type(id, text string) error {
	d.Settle(id)
	unlock := d.agents.Lock(id)
	err := d.prompt(id, text, false, true)
	unlock()
	return d.stampActive(id, err)
}

// PromptHeld is Prompt for a caller that holds the agent's lock already
// (the queue service: controller.HeldPrompter). It doesn't wait for a fresh
// screen: the caller calls Settle before it takes the lock.
func (d *Daemon) PromptHeld(id, text string, interrupt bool) error {
	return d.stampActive(id, d.prompt(id, text, interrupt, false))
}

// TypeHeld is Type for a caller that holds the agent's lock already.
func (d *Daemon) TypeHeld(id, text string) error {
	return d.stampActive(id, d.prompt(id, text, false, true))
}

// prompt checks that the agent can take the prompt, then types it. The
// caller holds the agent's lock, so nothing else acts on it in between.
func (d *Daemon) prompt(id, text string, interrupt, ahead bool) error {
	return d.promptHow(id, text, interrupt, ahead, 0)
}

// promptHow is prompt, with clear: the input box lines to empty first
// (PromptClean); 0 empties none.
func (d *Daemon) promptHow(id, text string, interrupt, ahead bool, clear int) error {
	e, ok := d.Store.Get(id)
	if !ok {
		return apperrors.ErrAgentNotFound
	}
	app, h, inHarness := d.appOf(e)
	how := prompt.Now
	switch {
	case interrupt:
		how = prompt.Interrupt
	case ahead:
		how = prompt.Type
	}
	stop, err := agent.CanTakePrompt(agent.Target{
		Status: e.A.Status,
		Tool:   e.A.Tool,
		// Claude started here (hooks) and agents in an app (the app says) have
		// a status to trust; other tools show "running" until they exit.
		Trusted:  e.A.Tool == "claude" || inHarness,
		ReadOnly: !inHarness && e.External,
	}, how)
	if err != nil {
		return err
	}
	if stop {
		if err := d.interrupt(id); err != nil {
			return err
		}
		time.Sleep(afterInterrupt)
	}
	var t terminal.Terminal
	switch {
	case inHarness:
		t = app
	case e.TmuxName == "":
		// Never let tmux pick a session: an empty target is its "current" one.
		return fmt.Errorf("%w: the deck has no terminal for this agent", apperrors.ErrReadOnly)
	default:
		t, h = d.tmuxTerm(), tmuxHandle(e)
	}
	if clear > 0 {
		err = clearInput(t, h, clear)
		if errors.Is(err, terminal.ErrNoKey) {
			log.Printf("prompt %s: %s can't clear the input line; typing the prompt without", id, appName(e.A.App))
			err = nil
		}
		if err != nil {
			return err
		}
	}
	err = typePrompt(t, h, text)
	if err != nil {
		return err
	}
	log.Printf("prompt %s: %d bytes typed", id, len(text))
	return nil
}

// WaitReady waits until an agent the deck just started can take a prompt:
// its screen has drawn and stayed still for a second, and a Claude agent
// has started its session (idle). It returns apperrors.ErrAgentAsking when the
// agent asks something first (trusting the folder), apperrors.ErrAgentExited when
// it quit.
func (d *Daemon) WaitReady(id string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	last, still := "", time.Now()
	for {
		e, ok := d.Store.Get(id)
		if !ok {
			return apperrors.ErrAgentNotFound
		}
		switch e.A.Status {
		case model.Exited:
			return apperrors.ErrAgentExited
		case model.Waiting:
			return apperrors.ErrAgentAsking
		}
		screen, _ := d.tmuxTerm().Capture(tmuxHandle(e), 0)
		if screen != last {
			last, still = screen, time.Now()
		}
		ready := strings.TrimSpace(screen) != "" && time.Since(still) >= time.Second
		if e.A.Tool == "claude" {
			ready = ready && e.A.Status == model.Idle
		}
		if ready {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the agent wasn't ready for a prompt after %s: look at it with get_agent, then use send_prompt", timeout)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// Settling says whether the agent may not take typing yet: a Claude agent
// the deck runs in tmux whose session started less than settleAfter ago
// (controller.Settler). The queue worker leaves such an agent for a later
// pass rather than wait for it.
func (d *Daemon) Settling(id string) bool {
	e, ok := d.Store.Get(id)
	if !ok {
		return false
	}
	_, _, inHarness := d.appOf(e)
	return justStarted(e, inHarness)
}

// Settle waits until a Settling agent's screen has stayed still for
// settleStill, settleMax at most. It holds no lock, so other callers and
// other agents' prompts aren't kept waiting: the caller takes the agent's
// lock after it, and the prompt checks the status again then (a hook may
// have put the agent into waiting meanwhile).
func (d *Daemon) Settle(id string) {
	e, ok := d.Store.Get(id)
	if !ok {
		return
	}
	if _, _, inHarness := d.appOf(e); !justStarted(e, inHarness) {
		return
	}
	settle(d.tmuxTerm(), tmuxHandle(e))
}

// justStarted: a Claude agent in tmux whose session started less than
// settleAfter ago.
func justStarted(e sessions.Entry, inHarness bool) bool {
	return e.A.Tool == "claude" && !inHarness && e.TmuxName != "" && !e.RunStart.IsZero() && time.Since(e.RunStart) < settleAfter
}

// settle waits until the session's screen has stayed still for
// settleStill, or settleMax has passed.
func settle(t terminal.Terminal, h terminal.Handle) {
	deadline := time.Now().Add(settleMax)
	last, still := "", time.Now()
	for first := true; ; first = false {
		screen, _ := t.Capture(h, 0)
		if first || screen != last {
			last, still = screen, time.Now()
		}
		if time.Since(still) >= settleStill || time.Now().After(deadline) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// maxClearLines: the most lines clearInput empties. Claude Code and Codex
// fold a long paste into one line.
const maxClearLines = 100

// clearInput empties lines lines of the input box (at most maxClearLines),
// from the last up: each line is cleared, then Backspace joins it to the
// one above. On a box that is empty already it changes nothing.
func clearInput(t terminal.Terminal, h terminal.Handle, lines int) error {
	n := min(lines, maxClearLines)
	keys := make([]terminal.Key, 0, 2*n)
	for range n - 1 {
		keys = append(keys, terminal.ClearLine, terminal.Backspace)
	}
	return t.Send(h, "", append(keys, terminal.ClearLine)...)
}

// appName names where an agent runs, for the log.
func appName(app string) string {
	if app == "" {
		return "tmux"
	}
	return app
}

// typePrompt types a prompt the way a person would: the text as one paste
// (its newlines don't submit it), then Enter on its own.
func typePrompt(t terminal.Terminal, h terminal.Handle, text string) error {
	if err := t.Paste(h, text); err != nil {
		return err
	}
	time.Sleep(beforeEnter)
	if err := t.Send(h, "", terminal.Enter); err != nil {
		// The text is in the box without Enter.
		return apperrors.TypedPartly(err)
	}
	return nil
}
