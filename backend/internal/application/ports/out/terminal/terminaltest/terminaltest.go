// Package terminaltest is the contract every adapter of the terminal port
// meets: what the deck asks of a terminal, and what has to reach it for each
// ask. Each adapter's package runs Run on it: tmux against a tmux server of
// the test's own, Orca, herdr and cmux against their recorded answers, and
// memory.Terminal as it is.
//
//	type          a prompt: Paste, then Enter (two lines, then one)
//	keys          an answer's key, typed as it is, without Enter
//	keys-named    keys by name: Up, Down, Enter
//	interrupt     Esc
//	other-app     a handle of another app is refused (ErrOtherApp), nothing sent
//	focus         an app shows the agent (App only)
//	capture       the screen, exactly
//	capture-back  the screen with 40 lines of history
//	list          the agent is listed
//	kill          stops the agent; an app refuses (ErrAppRuns) and sends nothing
//
// Once an agent is gone, typing fails with an error, never a hang, a panic
// or a silent success, and list no longer has it.
package terminaltest

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
)

// Case is one terminal under the contract.
type Case struct {
	Term   terminal.Terminal
	Handle terminal.Handle

	// Sent is what reached the terminal since the last call, waiting up to
	// a few seconds for want to arrive.
	Sent func(t *testing.T, want string) string
	// Want is what must reach the terminal for each ask.
	Want map[string]string
	// Screen is what capture gives back; Back what it gives with 40 lines
	// of history ("" for the same as Screen).
	Screen, Back string
	// FocusErr: focus fails like this here, by design (nil: it works).
	FocusErr func(error) bool
	// Kills: kill stops the agent, rather than refuse.
	Kills bool
	// Gone makes the agent go away.
	Gone func(t *testing.T)
	// AnyApp: a fake that takes a handle of any app (memory.Terminal).
	AnyApp bool
	// After, when set, runs after each ask.
	After func(t *testing.T, ask string)
}

// The text the asks type.
const (
	Prompt = "fix the tests\nthen commit"
	Line   = "fix the tests"
	Key    = "2"
)

// Run checks one terminal against the contract.
func Run(t *testing.T, c Case) {
	t.Helper()
	term, h := c.Term, c.Handle
	check := func(ask string) {
		t.Helper()
		if got := c.Sent(t, c.Want[ask]); got != c.Want[ask] {
			t.Errorf("%s sent:\n%q\nwant\n%q", ask, got, c.Want[ask])
		}
		if c.After != nil {
			c.After(t, ask)
		}
	}
	listed := func() bool {
		t.Helper()
		hs, err := term.List()
		if err != nil {
			t.Logf("list: %v", err)
		}
		return slices.ContainsFunc(hs, func(x terminal.Handle) bool { return x.ID == h.ID })
	}
	typ := func(text string) error {
		if err := term.Paste(h, text); err != nil {
			return err
		}
		return term.Send(h, "", terminal.Enter)
	}

	if !listed() {
		t.Fatalf("list: %q not running", h.ID)
	}
	check("list")

	if s, err := term.Capture(h, 0); err != nil || s != c.Screen {
		t.Errorf("capture: %v\n%q\nwant\n%q", err, s, c.Screen)
	}
	check("capture")
	back := c.Back
	if back == "" {
		back = c.Screen
	}
	if s, err := term.Capture(h, 40); err != nil || s != back {
		t.Errorf("capture with history: %v\n%q\nwant\n%q", err, s, back)
	}
	check("capture-back")

	for _, x := range []struct{ ask, text string }{{"type", Prompt}, {"type-line", Line}} {
		if err := typ(x.text); err != nil {
			t.Errorf("%s: %v", x.ask, err)
		}
		check(x.ask)
	}
	if err := term.Send(h, Key); err != nil {
		t.Errorf("keys: %v", err)
	}
	check("keys")
	if err := term.Send(h, "", terminal.Up, terminal.Down, terminal.Enter); err != nil {
		t.Errorf("keys by name: %v", err)
	}
	check("keys-named")
	if err := term.Send(h, "", terminal.Escape); err != nil {
		t.Errorf("interrupt: %v", err)
	}
	check("interrupt")

	if !c.AnyApp {
		other := h
		other.App = "another-app"
		_, capErr := term.Capture(other, 0)
		errs := []error{term.Paste(other, Line), term.Send(other, Key, terminal.Enter), capErr, term.Kill(other)}
		if app, ok := term.(terminal.App); ok {
			errs = append(errs, app.Focus(other))
		}
		for i, err := range errs {
			if !errors.Is(err, terminal.ErrOtherApp) {
				t.Errorf("other-app: call %d gave %v, want ErrOtherApp", i, err)
			}
		}
		check("other-app")
	}

	if app, ok := term.(terminal.App); ok {
		err := app.Focus(h)
		switch {
		case c.FocusErr == nil && err != nil:
			t.Errorf("focus: %v", err)
		case c.FocusErr != nil && !c.FocusErr(err):
			t.Errorf("focus: %v, not the expected refusal", err)
		}
		check("focus")
	}

	err := term.Kill(h)
	switch {
	case c.Kills && err != nil:
		t.Errorf("kill: %v", err)
	case !c.Kills && !errors.Is(err, terminal.ErrAppRuns):
		t.Errorf("kill: %v; an app runs this agent, the deck must not stop it", err)
	}
	check("kill")
	if c.Kills && listed() {
		t.Errorf("kill: %q still running", h.ID)
	}

	c.Gone(t)
	for ask, f := range map[string]func() error{
		"type":      func() error { return typ(Prompt) },
		"keys":      func() error { return term.Send(h, Key) },
		"interrupt": func() error { return term.Send(h, "", terminal.Escape) },
	} {
		if err := within(t, ask, f); err == nil {
			t.Errorf("%s on a gone agent: no error", ask)
		}
	}
	if s, err := term.Capture(h, 0); err == nil && s != "" {
		t.Errorf("capture on a gone agent: %q", s)
	}
	if listed() {
		t.Errorf("list: a gone agent %q is still listed", h.ID)
	}
}

// within runs f with a time limit: a gone agent fails fast, it never hangs.
// After the limit it still waits for f, so f never outlives the test.
func within(t *testing.T, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Errorf("%s: no answer after 10 s", what)
		<-done
		t.FailNow()
		return nil
	}
}
