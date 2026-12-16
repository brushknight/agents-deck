package golden

import (
	"fmt"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/decklink/linkpb"
)

// The sentences that say why the deck can't type into a session, as the
// daemon itself gives them (not the fake controller), over HTTP and over
// Deck Link: a Claude session started by hand in another terminal, a Codex
// app session, and an agent the deck has no terminal for. None of them
// reaches a terminal.
func TestReadOnlyThroughTheDaemon(t *testing.T) {
	d := newDeck(t, false)
	agents := []*sessions.Entry{
		{External: true, A: model.Agent{ID: "h4nd01", Slot: 11, Title: "by hand", Tool: "claude", Status: model.Idle, External: true, Cwd: "/work/notes"}},
		{External: true, A: model.Agent{ID: "c0dex1", Slot: 12, Title: "codex app", Tool: "codex", Status: model.Idle, External: true, Cwd: "/work/tools"}},
		{A: model.Agent{ID: "n0term", Slot: 13, Title: "no terminal", Tool: "claude", Status: model.Idle, Cwd: "/work"}},
	}
	for _, e := range agents {
		d.srv.Store.Add(e)
	}
	d.srv.Ctl = &daemon.Daemon{Store: d.srv.Store}
	bd := plugIn(t, d, access.Admin)
	var b strings.Builder
	for _, e := range agents {
		id := e.A.ID
		w := d.device(deviceOf[access.Admin], "POST", "/v1/agents/"+id+"/prompt", `{"text": "hello"}`)
		fmt.Fprintf(&b, "%s (%s)\n  http:      %d %s\n", e.A.Title, id, w.Code, body(w.Body.Bytes()))
		res := bd.reply(bd.send(&linkpb.Frame{Body: &linkpb.Frame_SendPrompt{SendPrompt: &linkpb.SendPrompt{AgentId: id, Text: "hello"}}}))
		fmt.Fprintf(&b, "  deck link: %s\n", res)
	}
	check(t, "readonly.txt", []byte(b.String()))
}
