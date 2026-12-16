package scripted

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

var t0 = time.Date(2026, 1, 12, 9, 0, 0, 0, time.UTC)

// arrive is the fleet of s as the deck would hold it at now.
func arrive(s *Script, now time.Time) map[string]*sessions.Entry {
	out := map[string]*sessions.Entry{}
	for _, a := range s.Fleet(now) {
		e := &sessions.Entry{A: a.Agent}
		a.Settle.Apply(e)
		out[a.Agent.ID] = e
	}
	return out
}

// The built-in fleet arrives with its times counted back from now, and a
// still fleet keeps each agent's last activity the same time ago.
func TestBuiltinArrivesAndHoldsStill(t *testing.T) {
	s, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "" || s.Steady {
		t.Errorf("the built-in fleet names the deck %q, steady %v", s.Name, s.Steady)
	}
	fleet := arrive(s, t0)
	if len(fleet) != 13 {
		t.Fatalf("%d agents, want the fixture's 13", len(fleet))
	}
	for i, a := range s.Fleet(t0) {
		e := fleet[a.Agent.ID]
		if want := t0.Add(-time.Duration(20+i*7) * time.Minute); !e.A.StartedAt.Equal(want) {
			t.Errorf("%s started %s, want %s", e.A.ID, e.A.StartedAt, want)
		}
		if want := t0.Add(-time.Duration(1+i*3) * time.Minute); !e.A.StatusSince.Equal(want) {
			t.Errorf("%s status since %s, want %s", e.A.ID, e.A.StatusSince, want)
		}
		if e.PromptN != 100 || e.A.Slot != a.Agent.Slot {
			t.Errorf("%s: promptN %d, slot %d", e.A.ID, e.PromptN, e.A.Slot)
		}
	}
	later := t0.Add(10 * time.Minute)
	for id, e := range fleet {
		ago, known := lastActive[id]
		if known != !e.A.LastActive.IsZero() || known && !e.A.LastActive.Equal(t0.Add(-ago)) {
			t.Errorf("%s arrived last active %s, want %s ago", id, e.A.LastActive, ago)
		}
		changed := s.Tick(Still, nil, later).Apply(e)
		if changed != known || known && !e.A.LastActive.Equal(later.Add(-ago)) {
			t.Errorf("%s held still: changed %v, last active %s", id, changed, e.A.LastActive)
		}
	}
}

const dataset = `{"server": {"name": "made-up studio"}, "steady": true, "agents": [
 {"id": "b0ard5", "status": "running", "cwd": "/work/boards", "hat": {"shape": "cap", "color": "teal"},
  "context": {"used": 1000, "window": 10000}, "statusAgo": "4m", "startedAgo": "1h", "lastActiveAgo": "20s",
  "activities": [{"tool": "Read", "detail": "a.c"}, {"tool": "Edit", "detail": "a.c"}, {"tool": "Bash", "detail": "make"}],
  "subagents": [{"id": "sa1", "tool": "Grep", "tools": ["Grep", "Read", "Glob"]}]},
 {"id": "r3v1ew", "status": "idle", "lastAnswer": "done", "statusAgo": "9m"}]}`

// one is a chance that always draws n.
type one int64

func (n one) Int63() int64 { return int64(n) << 32 }
func (one) Seed(int64)     {}

// A dataset's own times, hat and name; a steady agent goes through its
// own tool lines in order, one each move, and its subagents through
// theirs, and its context stops short of full.
func TestSteadyGoesThroughItsLists(t *testing.T) {
	s, err := Parse([]byte(dataset))
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "made-up studio" || !s.Steady {
		t.Errorf("name %q, steady %v", s.Name, s.Steady)
	}
	if h := s.Hat("/work/boards/"); h == nil || h.Shape != "cap" || s.Hat("/work") != nil {
		t.Errorf("hats: %v, %v", h, s.Hat("/work"))
	}
	fleet := arrive(s, t0)
	b, r := fleet["b0ard5"], fleet["r3v1ew"]
	if !b.A.StartedAt.Equal(t0.Add(-time.Hour)) || !b.A.StatusSince.Equal(t0.Add(-4*time.Minute)) || !b.A.LastActive.Equal(t0.Add(-20*time.Second)) {
		t.Errorf("b0ard5 times: %s %s %s", b.A.StartedAt, b.A.StatusSince, b.A.LastActive)
	}
	if !r.A.LastAnswerAt.Equal(r.A.StatusSince) {
		t.Errorf("r3v1ew answered at %s, want as it finished (%s)", r.A.LastAnswerAt, r.A.StatusSince)
	}
	// 0: every draw says "move on", and "change tool" to the subagent.
	rnd := rand.New(one(0))
	var tools, subs []string
	for i := range 4 {
		now := t0.Add(time.Duration(i+1) * Every)
		if !s.Tick(Steady, rnd, now).Apply(b) {
			t.Fatalf("move %d changed nothing", i)
		}
		if s.Tick(Steady, rnd, now).Apply(r) {
			t.Error("an idle agent moved")
		}
		tools = append(tools, b.A.Activity.Tool)
		subs = append(subs, b.A.Subagents[0].Tool)
		if !b.A.LastActive.Equal(now) {
			t.Errorf("move %d: last active %s, want %s", i, b.A.LastActive, now)
		}
	}
	if got := strings.Join(tools, " "); got != "Read Edit Bash Read" {
		t.Errorf("tool lines %q", got)
	}
	if got := strings.Join(subs, " "); got != "Read Glob Grep Read" {
		t.Errorf("subagent tools %q", got)
	}
	if b.A.Context.Used > b.A.Context.Window*9/10 || b.A.Status != model.Running {
		t.Errorf("context %d of %d, %s", b.A.Context.Used, b.A.Context.Window, b.A.Status)
	}
}

// A busy agent asks (draw 0) or finishes (draw 1) now and then; on any
// other draw it changes tool and grows.
func TestBusyAsksAndFinishes(t *testing.T) {
	s, _ := Builtin()
	for _, c := range []struct {
		draw   int64
		status model.Status
	}{{0, model.Waiting}, {1, model.Idle}, {2, model.Running}} {
		e := &sessions.Entry{A: model.Agent{ID: "k3f9a2", Status: model.Running, Folder: "shop", Context: model.Context{Window: 200000}}, PromptN: 100}
		if !s.Tick(Busy, rand.New(one(c.draw)), t0).Apply(e) {
			t.Fatalf("draw %d: nothing moved", c.draw)
		}
		if e.A.Status != c.status {
			t.Errorf("draw %d: %s, want %s", c.draw, e.A.Status, c.status)
		}
		grow := int64(2000 + c.draw)
		if e.A.Tokens.Output != grow/8 || e.A.Context.Used != grow || !e.A.LastActive.Equal(t0) {
			t.Errorf("draw %d: output %d, context %d, last active %s", c.draw, e.A.Tokens.Output, e.A.Context.Used, e.A.LastActive)
		}
		switch c.status {
		case model.Waiting:
			if w := e.A.Waiting; w == nil || w.ID != "p101" || w.Kind != "permission" || len(w.Options) != 3 || w.Options[2].Label != "no" {
				t.Errorf("the question: %+v", w)
			}
		case model.Idle:
			if !e.A.Unseen {
				t.Error("a finished agent isn't unseen")
			}
		}
	}
	idle := &sessions.Entry{A: model.Agent{Status: model.Idle}}
	if s.Tick(Busy, rand.New(one(0)), t0).Apply(idle) {
		t.Error("an idle agent moved")
	}
	if Every != 3*time.Second {
		t.Errorf("the fleet moves every %s, want 3s", Every)
	}
}

// What a simulated agent does with what reached its terminal.
func TestHeard(t *testing.T) {
	s, _ := Parse([]byte(dataset))
	prompt := "\x1b[200~fix it\nplease\x1b[201~<Enter>"
	for _, c := range []struct {
		name, typed string
		from        model.Status
		status      model.Status
		lastPrompt  string
		activity    string
		subagents   int
	}{
		{"a prompt to an idle agent", prompt, model.Idle, model.Running, "fix it\nplease", "", 1},
		{"a prompt to a waiting agent", prompt, model.Waiting, model.Running, "fix it\nplease", "", 1},
		{"a prompt typed ahead", prompt, model.Running, model.Running, "fix it\nplease", "Edit", 1},
		{"Esc", "<Escape>", model.Running, model.Idle, "", "", 0},
		{"Esc to an exited agent", "<Escape>", model.Exited, model.Idle, "", "", 0},
		{"an answer that goes on", "1", model.Running, model.Running, "", "Read", 1},
		{"an answer that stops", "3", model.Idle, model.Idle, "", "", 1},
		{"a paste without Enter", "\x1b[200~fix it\x1b[201~", model.Idle, model.Idle, "", "", 1},
	} {
		e := &sessions.Entry{A: model.Agent{ID: "b0ard5", Status: c.from, Activity: &model.Activity{Tool: "Edit"},
			Subagents: []model.Subagent{{ID: "sa1"}}}}
		if c.from == model.Waiting {
			e.A.Waiting = &model.Prompt{ID: "p1"}
		}
		e.A.Activity = nil
		if c.from == model.Running {
			e.A.Activity = &model.Activity{Tool: "Edit"}
		}
		s.step["b0ard5"] = 2
		s.Heard(c.typed, t0).Apply(e)
		act := ""
		if e.A.Activity != nil {
			act = e.A.Activity.Tool
		}
		if e.A.Status != c.status || e.A.LastPrompt != c.lastPrompt || act != c.activity || len(e.A.Subagents) != c.subagents || e.A.Waiting != nil {
			t.Errorf("%s: %s, prompt %q, activity %q, %d subagents, waiting %v", c.name, e.A.Status, e.A.LastPrompt, act, len(e.A.Subagents), e.A.Waiting)
		}
		if c.activity == "Read" && (s.step["b0ard5"] != 1 || !e.A.LastActive.Equal(t0)) {
			t.Errorf("%s: back at step %d, last active %s", c.name, s.step["b0ard5"], e.A.LastActive)
		}
	}
}

// A dataset that would show up broken is refused, and says why.
func TestParseRefuses(t *testing.T) {
	for raw, want := range map[string]string{
		`{"agents": []}`: "no agents",
		`{"agents": [{"id": "a", "status": "idle", "colour": "red"}]}`:                                                                     "unknown field",
		`{"agents": [{"id": "a", "status": "waiting"}]}`:                                                                                   "a waiting agent needs",
		`{"agents": [{"id": "a", "status": "idle", "statusAgo": "soon"}]}`:                                                                 "is not a time ago",
		`{"agents": [{"id": "a", "status": "idle"}, {"id": "a", "status": "idle"}]}`:                                                       "used twice",
		`{"agents": [{"id": "a", "status": "waiting", "waiting": {"id": "p1", "options": [{"key": "1", "label": "yes"}, {"key": "2"}]}}]}`: "needs a key and a label",
		`{"agents": [{"id": "a", "status": "waiting", "waiting": {"id": "p1", "options": [{"label": "yes"}]}}]}`:                           "needs a key and a label",
	} {
		if _, err := Parse([]byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", raw, err, want)
		}
	}
}
