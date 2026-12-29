package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

func hoHereID(m *Moves, id, folder string) (Moved, error) {
	return m.Here(context.Background(), agenthandover.MoveHereCommand{AgentID: id, Folder: folder,
		Caller: access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)})
}

// cancelled is a hook's log of the handover/done calls that cancel, by
// agent id there.
type cancelled struct {
	mu  sync.Mutex
	ids []string
}

func (c *cancelled) saw(id, rest string, body []byte) {
	var in struct{ Cancel bool }
	if rest == "handover/done" && json.Unmarshal(body, &in) == nil && in.Cancel {
		c.mu.Lock()
		c.ids = append(c.ids, id)
		c.mu.Unlock()
	}
}

func (c *cancelled) list() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.ids...)
}

// A part of the conversation that fails mid-transfer: nothing starts
// here, attic is told (its export dropped, the agent ended there and
// resumable), and the move can be tried again.
func TestHandoverPartFailsMidTransfer(t *testing.T) {
	failRead := true
	var c cancelled
	here, _, hm, sm, hf, _ := hoPairWith(t, func(id, rest string, body []byte) (int, []byte, bool) {
		c.saw(id, rest, body)
		if rest == "handover/read" && failRead {
			return 500, []byte(`{"error":"made-up: the disk went away"}`), true
		}
		return 0, nil, false
	})
	hf.fetch = true
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "didn't arrive") || !strings.Contains(err.Error(), "the disk went away") ||
		!strings.Contains(err.Error(), "agentctl resume k3f9a2@a brings it back there") {
		t.Fatalf("said: %v", err)
	}
	if hm.arrived != 0 || len(sm.dismissed) != 0 || len(c.list()) != 1 {
		t.Fatalf("arrived %d, dismissed %v, cancelled %v", hm.arrived, sm.dismissed, c.list())
	}
	failRead = false
	if res, err := hoHere(here, "/w/shop"); err != nil || res.ID != "n3w1d0" || res.Left != "" || len(sm.dismissed) != 1 {
		t.Fatalf("again: %+v %v, dismissed %v", res, err, sm.dismissed)
	}
}

// A manifest this machine refuses (a session id that isn't one): nothing
// is written, and attic is told.
func TestHandoverManifestRefused(t *testing.T) {
	var c cancelled
	here, _, hm, sm, hf, _ := hoPairWith(t, func(id, rest string, body []byte) (int, []byte, bool) {
		c.saw(id, rest, body)
		if rest == "handover/export" {
			b, _ := json.Marshal(handover.Manifest{SessionID: "../../etc", Files: 1, Bytes: 1, Archive: hoArchive})
			return 200, b, true
		}
		if rest == "handover/done" {
			return 200, []byte(`{}`), true
		}
		return 0, nil, false
	})
	_, err := hoHere(here, "/w/shop")
	if err == nil || !strings.Contains(err.Error(), "refuses: not a session id") || !strings.Contains(err.Error(), "agentctl resume k3f9a2@a brings it back there") {
		t.Fatalf("said: %v", err)
	}
	if hf.plain+hf.back != 0 || hm.arrived != 0 || len(sm.dismissed) != 0 || len(c.list()) != 1 {
		t.Fatalf("written %d, arrived %d, dismissed %v, cancelled %v", hf.plain+hf.back, hm.arrived, sm.dismissed, c.list())
	}
}

// One conversation arriving twice at once (two agents there holding it):
// the second is refused and its own export cancelled, never the first's,
// which finishes.
func TestHandoverTwoArrivalsOfOneConversation(t *testing.T) {
	var c cancelled
	here, _, hm, sm, hf, _ := hoPairWith(t, func(id, rest string, body []byte) (int, []byte, bool) {
		c.saw(id, rest, body)
		if id != "x9y8z7@a" {
			return 0, nil, false
		}
		if rest == "handover/export" {
			b, _ := json.Marshal(handover.Manifest{SessionID: hoSession, Files: 1, Bytes: 6, Archive: hoArchive})
			return 200, b, true
		}
		return 200, []byte(`{}`), true
	})
	hf.writing = make(chan struct{})
	type result struct {
		res Moved
		err error
	}
	first := make(chan result, 1)
	go func() {
		res, err := hoHereID(here, "k3f9a2@a", "/w/shop")
		first <- result{res, err}
	}()
	<-hf.writing // the first is writing the conversation here
	_, err := hoHereID(here, "x9y8z7@a", "/w/other")
	if err == nil || !strings.Contains(err.Error(), "arriving here already") {
		t.Fatalf("second: %v", err)
	}
	if got := c.list(); len(got) != 1 || got[0] != "x9y8z7@a" {
		t.Fatalf("cancelled %v, want only the second's", got)
	}
	hf.writing <- struct{}{}
	r := <-first
	if r.err != nil || r.res.ID != "n3w1d0" || r.res.Left != "" || hm.arrived != 1 || len(sm.dismissed) != 1 {
		t.Fatalf("first: %+v %v, arrived %d, dismissed %v", r.res, r.err, hm.arrived, sm.dismissed)
	}
}

// handover/done fails after the agent started here: the move stands (the
// files are kept, it is no longer marked handed away), and the answer
// says it still shows on attic, ended, to dismiss there.
func TestHandoverDoneFailsAfterStart(t *testing.T) {
	here, _, hm, sm, hf, away := hoPairWith(t, func(id, rest string, body []byte) (int, []byte, bool) {
		var in struct{ Cancel bool }
		if rest == "handover/done" && json.Unmarshal(body, &in) == nil && !in.Cancel {
			return 503, []byte(`{"error":"made-up: attic is stopping"}`), true
		}
		return 0, nil, false
	})
	away.Mark(hoSession, "attic")
	res, err := hoHere(here, "/w/shop")
	if err != nil || res.ID != "n3w1d0" {
		t.Fatalf("%+v %v", res, err)
	}
	if !strings.Contains(res.Left, "still shows on attic, ended") || !strings.Contains(res.Left, "attic is stopping") ||
		!strings.Contains(res.Left, "dismiss it there") {
		t.Fatalf("left: %q", res.Left)
	}
	if hm.arrived != 1 || hf.kept != 1 || hf.undone != 0 || len(sm.dismissed) != 0 || away.Was(hoSession, "attic") {
		t.Fatalf("arrived %d kept %d undone %d dismissed %v away %v", hm.arrived, hf.kept, hf.undone, sm.dismissed, away)
	}
}
