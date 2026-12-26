package daemon

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
)

// noLineTerm is a terminal that can't clear a line, as herdr and cmux.
type noLineTerm struct{ *memory.Terminal }

func (t noLineTerm) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	for _, k := range keys {
		if k == terminal.ClearLine || k == terminal.Backspace {
			return terminal.ErrNoKey
		}
	}
	return t.Terminal.Send(h, text, keys...)
}

// PromptClean empties as many lines of the input box as the prompt has,
// then types it as Prompt does. Prompt itself clears nothing.
func TestPromptClean(t *testing.T) {
	fastPrompts(t)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	for _, c := range []struct {
		name  string
		clean bool
		text  string
		want  string
	}{
		{"one line", true, "fix it", "<ClearLine>\x1b[200~fix it\x1b[201~<Enter>"},
		{"three lines", true, "a\nb\nc", "<ClearLine><Backspace><ClearLine><Backspace><ClearLine>\x1b[200~a\nb\nc\x1b[201~<Enter>"},
		{"plain prompt", false, "fix it", "\x1b[200~fix it\x1b[201~<Enter>"},
	} {
		mem := &memory.Terminal{}
		d := &Daemon{Store: store.New(nil, "test", "0"), term: mem}
		id := store.NewID()
		e := &sessions.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
		e.TmuxName = "a-" + id
		d.Store.Add(e)
		mem.Start("a-"+id, "")
		var err error
		if c.clean {
			err = d.PromptClean(id, c.text, strings.Count(c.text, "\n")+1)
		} else {
			err = d.Prompt(id, c.text, false)
		}
		if got := mem.Got("a-" + id); err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
}

// A long prompt clears at most maxClearLines lines.
func TestPromptCleanCapsLines(t *testing.T) {
	mem := &memory.Terminal{}
	mem.Start("a", "")
	text := ""
	for range 300 {
		text += "line\n"
	}
	if err := clearInput(mem, terminal.Handle{ID: "a"}, strings.Count(text, "\n")+1); err != nil {
		t.Fatal(err)
	}
	got := mem.Got("a")
	if n := strings.Count(got, "<ClearLine>"); n != maxClearLines {
		t.Errorf("%d lines cleared", n)
	}
}

// A terminal that can't clear a line still gets the prompt, unchanged.
func TestPromptCleanWithoutTheKeys(t *testing.T) {
	fastPrompts(t)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	mem := &memory.Terminal{}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: noLineTerm{mem}}
	id := store.NewID()
	e := &sessions.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
	e.TmuxName = "a-" + id
	d.Store.Add(e)
	mem.Start("a-"+id, "")
	if err := d.PromptClean(id, "fix it", 1); err != nil {
		t.Fatal(err)
	}
	if got := mem.Got("a-" + id); got != "\x1b[200~fix it\x1b[201~<Enter>" {
		t.Errorf("%q", got)
	}
}

// PromptClean empties the lines it is given, not the new prompt's: the box
// holds what was left there.
func TestPromptCleanClearsTheLinesLeft(t *testing.T) {
	fastPrompts(t)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	mem := &memory.Terminal{}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: mem}
	id := store.NewID()
	e := &sessions.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
	e.TmuxName = "a-" + id
	d.Store.Add(e)
	mem.Start("a-"+id, "")
	if err := d.PromptClean(id, "urgent", 3); err != nil {
		t.Fatal(err)
	}
	want := "<ClearLine><Backspace><ClearLine><Backspace><ClearLine>\x1b[200~urgent\x1b[201~<Enter>"
	if got := mem.Got("a-" + id); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// enterFails is a terminal whose Enter, or whose paste, fails.
type enterFails struct {
	*memory.Terminal
	paste bool // the paste fails, before any key
}

func (t enterFails) Paste(h terminal.Handle, text string) error {
	if t.paste {
		return errors.New("no such session")
	}
	return t.Terminal.Paste(h, text)
}

func (t enterFails) Send(h terminal.Handle, text string, keys ...terminal.Key) error {
	if slices.Contains(keys, terminal.Enter) {
		return errors.New("no such session")
	}
	return t.Terminal.Send(h, text, keys...)
}

// A prompt whose text went in without Enter fails as ErrTypedPartly; one
// that failed before any key doesn't.
func TestPromptTypedPartly(t *testing.T) {
	fastPrompts(t)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	for _, paste := range []bool{false, true} {
		mem := &memory.Terminal{}
		d := &Daemon{Store: store.New(nil, "test", "0"), term: enterFails{mem, paste}}
		id := store.NewID()
		e := &sessions.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
		e.TmuxName = "a-" + id
		d.Store.Add(e)
		mem.Start("a-"+id, "")
		err := d.Prompt(id, "fix it", false)
		if err == nil || errors.Is(err, apperrors.ErrTypedPartly) == paste {
			t.Errorf("paste fails %v: %v", paste, err)
		}
	}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: &memory.Terminal{}}
	if err := d.Prompt("nobody", "fix it", false); errors.Is(err, apperrors.ErrTypedPartly) {
		t.Errorf("no agent: %v", err)
	}
}

// PromptClean holds the agent's lock like Prompt: the clear, the paste and
// Enter of one prompt never interleave with another prompt's keys.
func TestPromptCleanTakesTheAgentLock(t *testing.T) {
	fastPrompts(t)
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	mem := &memory.Terminal{}
	d := &Daemon{Store: store.New(nil, "test", "0"), term: mem}
	id := store.NewID()
	e := &sessions.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
	e.TmuxName = "a-" + id
	d.Store.Add(e)
	mem.Start("a-"+id, "")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 4 {
		wg.Add(2)
		go func() { defer wg.Done(); errs <- d.PromptClean(id, fmt.Sprintf("c%d", i), 1) }()
		go func() { defer wg.Done(); errs <- d.Prompt(id, fmt.Sprintf("p%d", i), false) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	unit := regexp.MustCompile("^(<ClearLine>\x1b\\[200~c\\d\x1b\\[201~<Enter>|\x1b\\[200~p\\d\x1b\\[201~<Enter>)")
	got := mem.Got("a-" + id)
	for n := 0; n < 8; n++ {
		m := unit.FindString(got)
		if m == "" {
			t.Fatalf("prompt %d not whole: %q", n, got)
		}
		got = got[len(m):]
	}
	if got != "" {
		t.Errorf("left over: %q", got)
	}
}
