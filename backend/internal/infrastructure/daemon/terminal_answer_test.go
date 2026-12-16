package daemon

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// Answers on tmux go through the terminal port as text and keys by name.
// A menu (the folder trust question) gets the key, then arrows: Up past
// the top, Down to the option, Enter (the key first is a known quirk). A form's pick-any tab moves on with Tab.
// The test checks the bytes that reach the agent.
func TestTerminalAnswersOnTmux(t *testing.T) {
	if _, err := exec.LookPath(tmux.Bin); err != nil {
		t.Skip("no tmux: runs on macOS CI and wherever tmux is installed")
	}
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	ownTmux(t)
	d := &Daemon{Store: store.New(nil, "test", "0"), Agentctl: "/bin/true"}
	dir := t.TempDir()
	opts := []model.Option{{Key: "1", Label: "yes"}, {Key: "2", Label: "yes, and don't ask"}, {Key: "3", Label: "no"}}

	menu := &sessions.Entry{Session: sessions.Tmux("menu-" + store.NewID()), Menu: true, A: model.Agent{ID: store.NewID(), Tool: "claude",
		Status: model.Waiting, Cwd: dir, Waiting: &model.Prompt{ID: "p1", Kind: "question", Options: opts}}}
	form := &sessions.Entry{Session: sessions.Tmux("form-" + store.NewID()), A: model.Agent{ID: store.NewID(), Tool: "claude",
		Status: model.Waiting, Cwd: dir, Waiting: &model.Prompt{ID: "p2", Kind: "question", Options: opts}},
		Form: &agent.Form{PromptID: "p2", Typed: time.Now(), // just typed: no screen check yet
			Questions: []agent.FormQuestion{{Question: "toppings?", Multi: true, Options: []agent.FormOption{{Label: "cheese"}, {Label: "olives"}}}},
			Picked:    [][]int{nil}, Answered: []bool{false}}}

	for _, c := range []struct {
		e         *sessions.Entry
		key, want string
	}{
		// The second option. The literal "2" before the arrows is a known
		// quirk, the same before the port: the menus it's used on ignore a
		// digit today. Pinned as it is; dropping it is its own change.
		{menu, "2", "2\x1b[A\x1b[A\x1b[A\x1b[B\r"},
		{form, "1", "1"},  // tick cheese
		{form, "3", "\t"}, // done with this tab
	} {
		if _, ok := d.Store.Get(c.e.A.ID); !ok {
			d.Store.Add(c.e)
		}
		keys := startShell(t, c.e.TmuxName+c.key, dir, "  "+c.key)
		d.Store.Update(c.e.A.ID, func(x *sessions.Entry) bool { x.TmuxName = c.e.TmuxName + c.key; return true })
		cur, _ := d.Store.Get(c.e.A.ID)
		if err := d.Answer(c.e.A.ID, cur.A.Waiting.ID, c.key); err != nil {
			t.Fatalf("%s answer %s: %v", c.e.TmuxName, c.key, err)
		}
		var got []byte
		waitUntil(t, "the answer", func() bool { got, _ = os.ReadFile(keys); return len(got) >= len(c.want) })
		if string(got) != c.want {
			t.Errorf("%s answer %s: typed %q, want %q", c.e.TmuxName, c.key, got, c.want)
		}
	}
}
