package daemon

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/store"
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
		e := &store.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
		e.TmuxName = "a-" + id
		d.Store.Add(e)
		mem.Start("a-"+id, "")
		var err error
		if c.clean {
			err = d.PromptClean(id, c.text)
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
	if err := clearInput(mem, terminal.Handle{ID: "a"}, text); err != nil {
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
	e := &store.Entry{A: model.Agent{ID: id, Tool: "claude", Status: model.Idle}}
	e.TmuxName = "a-" + id
	d.Store.Add(e)
	mem.Start("a-"+id, "")
	if err := d.PromptClean(id, "fix it"); err != nil {
		t.Fatal(err)
	}
	if got := mem.Got("a-" + id); got != "\x1b[200~fix it\x1b[201~<Enter>" {
		t.Errorf("%q", got)
	}
}
