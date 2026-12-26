package store

import (
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/terminal"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Each part of a session gives the terminal port the handle its adapter
// reads, and a session built for one app has no other app's part.
func TestSessionHandles(t *testing.T) {
	for _, c := range []struct {
		name string
		got  terminal.Handle
		want terminal.Handle
	}{
		{"tmux", sessions.Tmux("a-k3f9a2").TmuxSession.Handle(), terminal.Handle{ID: "a-k3f9a2"}},
		{"orca", sessions.Orca("term-7", "pane-1").OrcaSession.Handle(), terminal.Handle{App: "orca", ID: "term-7"}},
		{"herdr", sessions.Herdr("/run/herdr.sock", "w1:p2").HerdrSession.Handle(), terminal.Handle{App: "herdr", ID: "w1:p2", Socket: "/run/herdr.sock"}},
		{"cmux", sessions.Cmux("surface-3").CmuxSession.Handle(), terminal.Handle{App: "cmux", ID: "surface-3"}},
	} {
		if c.got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, c.got, c.want)
		}
	}
	if s := sessions.Orca("term-7", "pane-1"); s.OrcaPane != "pane-1" || s.TmuxName != "" || s.HerdrPane != "" || s.CmuxSurface != "" {
		t.Errorf("an Orca session: %+v", s)
	}
}

// What a run learns of a session isn't kept: a copy of the entry keeps the
// handles but not the transcript's usage map.
func TestSessionCopy(t *testing.T) {
	e := &sessions.Entry{Session: sessions.Herdr("/run/herdr.sock", "w1:p2")}
	e.Offset, e.Pending = 120, "{\"partial"
	e.SetUsage("m1", "claude-test", model.Tokens{Input: 10})
	c := Copy(e)
	if c.HerdrPane != "w1:p2" || c.Offset != 120 || c.Pending != e.Pending || c.Usage != nil {
		t.Errorf("copy: %+v", c.Session)
	}
}
