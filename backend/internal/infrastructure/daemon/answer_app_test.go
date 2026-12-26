package daemon

import (
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/memory"
)

// An answer to an agent in an app types the option's key. An option with
// no key is refused: typing nothing would leave the agent asking while the
// deck showed it answered.
func TestAnswerInAppTypesTheKey(t *testing.T) {
	t.Setenv("AGENTSTERM_HOME", t.TempDir())
	for _, key := range []string{"2", ""} {
		term := &memory.Terminal{}
		term.Start("t1", "")
		d := &Daemon{Store: store.New(nil, "test", "0")}
		id := store.NewID()
		d.Store.Add(&sessions.Entry{External: true, A: model.Agent{ID: id, Tool: "claude", App: "orca", Status: model.Waiting, External: true,
			Waiting: &model.Prompt{ID: "p1", Kind: "question", Options: []model.Option{{Key: key, Label: "yes"}}}}})
		err := d.answerInApp(term, terminal.Handle{App: "orca", ID: "t1"}, id, "p1", key)
		e, _ := d.Store.Get(id)
		switch {
		case key != "" && (err != nil || term.Got("t1") != key || e.A.Status != model.Running):
			t.Errorf("key %q: err %v, typed %q, status %s", key, err, term.Got("t1"), e.A.Status)
		case key == "" && (!errors.Is(err, agent.ErrBadKey) || term.Got("t1") != "" || e.A.Status != model.Waiting):
			t.Errorf("empty key: err %v, typed %q, status %s", err, term.Got("t1"), e.A.Status)
		}
	}
}
