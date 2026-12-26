package scripted

import (
	"math/rand"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Script is a fleet and how it plays. Safe for concurrent use.
type Script struct {
	// Steady: the dataset asks for a steady fleet (see Pace).
	Steady bool
	// Name is the deck name the dataset asks for ("" = the usual one).
	Name string

	agents []FileAgent
	ago    map[string]time.Duration    // by agent: how long ago it was last active when the fleet arrived
	hats   map[string]model.Hat        // by working folder: the hat the dataset gives it
	acts   map[string][]model.Activity // by agent: what it does while it works, in order
	subs   map[string][]string         // by subagent ("agent/subagent"): the tools it goes through

	mu   sync.Mutex
	step map[string]int // by agent or subagent: where it is in its list
}

func newScript(f File, ago map[string]time.Duration) *Script {
	s := &Script{Steady: f.Steady, Name: f.Server.Name, agents: f.Agents, ago: map[string]time.Duration{},
		hats: map[string]model.Hat{}, acts: map[string][]model.Activity{}, subs: map[string][]string{}, step: map[string]int{}}
	for id, d := range ago {
		s.ago[id] = d
	}
	for _, fa := range f.Agents {
		a := fa.Agent
		for _, sub := range fa.Subagents {
			if len(sub.Tools) > 0 {
				s.subs[a.ID+"/"+sub.ID] = sub.Tools
			}
		}
		if a.Hat != nil && a.Cwd != "" {
			s.hats[hats.Clean(a.Cwd)] = *a.Hat
		}
		if len(fa.Activities) > 0 {
			s.acts[a.ID] = fa.Activities
		}
		if v, _ := parseAgo(fa.LastActiveAgo); v > 0 {
			s.ago[a.ID] = v
		}
	}
	return s
}

// Hat is the hat the dataset gives the agents working in cwd (nil: it
// names none, so the usual hat applies).
func (s *Script) Hat(cwd string) *model.Hat {
	h, ok := s.hats[hats.Clean(cwd)]
	if !ok {
		return nil
	}
	return &h
}

// Arrival is one agent of the fleet: the agent as the deck adds it, and the
// report that then sets it as the fixture has it.
type Arrival struct {
	Agent  model.Agent
	Settle sessions.Report
}

// Fleet is the fleet, in the fixture's order, with its times counted back
// from now.
func (s *Script) Fleet(now time.Time) []Arrival {
	var out []Arrival
	for i, fa := range s.agents {
		a := fa.Agent
		a.Subagents = nil
		for _, sub := range fa.Subagents {
			a.Subagents = append(a.Subagents, sub.Subagent)
		}
		started, since := time.Duration(20+i*7)*time.Minute, time.Duration(1+i*3)*time.Minute
		if v, _ := parseAgo(fa.StartedAgo); v > 0 {
			started = v
		}
		if v, _ := parseAgo(fa.StatusAgo); v > 0 {
			since = v
		}
		set := settle{slot: a.Slot, started: now.Add(-started), since: now.Add(-since)}
		if ago, ok := s.ago[a.ID]; ok {
			set.active, set.knows = now.Add(-ago), true
		}
		out = append(out, Arrival{Agent: a, Settle: set})
	}
	return out
}

// settle puts an arriving agent in its slot, with its times.
type settle struct {
	slot                   int
	started, since, active time.Time
	knows                  bool // its last activity is known
}

func (r settle) Apply(e *sessions.Entry) bool {
	e.A.Slot = r.slot
	e.A.StartedAt = r.started
	e.A.StatusSince = r.since
	if e.A.LastAnswer != "" {
		e.A.LastAnswerAt = e.A.StatusSince // it answered as it finished
	}
	e.PromptN = 100
	if r.knows {
		e.A.LastActive = r.active
	}
	return true
}

// Pace is how the fleet moves as time passes.
type Pace int

const (
	// Busy: working agents change tool and grow, and now and then one asks
	// for permission or finishes.
	Busy Pace = iota
	// Steady keeps everything on the deck: working agents go on working
	// (their activity line changes, their context grows), but nobody
	// finishes, nobody starts asking and no subagent leaves by itself. A
	// waiting agent waits until a screen answers it.
	Steady
	// Still keeps the fleet as the fixture has it: no activity, no status
	// changes, and each agent's last activity stays the same time ago.
	Still
)

// Every is how often the fleet moves.
const Every = 3 * time.Second

// activities are the tool lines of an agent with no list of its own.
var activities = []model.Activity{
	{Tool: "Read", Detail: "internal/auth/session.go"},
	{Tool: "Edit", Detail: "internal/auth/session.go"},
	{Tool: "Bash", Detail: "go test ./..."},
	{Tool: "Grep", Detail: "refreshToken"},
	{Tool: "Write", Detail: "internal/auth/session_test.go"},
	{Tool: "TodoWrite", Detail: "planning 5 steps"},
}

// Tick is one move of the fleet at now, as a report each agent takes in
// turn (r gives the chance).
func (s *Script) Tick(pace Pace, r *rand.Rand, now time.Time) sessions.Report {
	return tick{s: s, pace: pace, r: r, now: now}
}

type tick struct {
	s    *Script
	pace Pace
	r    *rand.Rand
	now  time.Time
}

func (t tick) Apply(e *sessions.Entry) bool {
	switch t.pace {
	case Still:
		return t.s.holdStill(e, t.now)
	case Steady:
		return t.s.steady(e, t.r, t.now)
	}
	return busy(e, t.r, t.now)
}

// busy: a working agent changes tool, grows, and now and then asks for
// permission or finishes.
func busy(e *sessions.Entry, r *rand.Rand, now time.Time) bool {
	if e.A.Status != model.Running {
		return false
	}
	act := activities[r.Intn(len(activities))]
	e.A.Activity = &act
	e.MarkActive(now)
	grow := int64(2000 + r.Intn(9000))
	e.A.Tokens.Output += grow / 8
	e.A.Tokens.CacheRead += grow * 4
	e.A.Context.Used = min(e.A.Context.Used+grow, e.A.Context.Window)
	e.A.CostUSD += float64(grow) * 0.000004
	switch r.Intn(40) {
	case 0:
		e.Apply(agent.Asked)
		e.A.Waiting = &model.Prompt{ID: e.NextPromptID(), Kind: "permission", Title: "run this command?",
			Detail: "rm -rf node_modules && npm ci", Context: "bash · ~/dev/" + e.A.Folder,
			Options: []model.Option{{Key: "1", Label: "yes", Primary: true}, {Key: "2", Label: "yes, and don't ask again for npm ci"}, {Key: "3", Label: "no"}}}
	case 1:
		e.Apply(agent.Done)
		e.A.Unseen = true // finished: hungry until focused
	}
	return true
}

// steady: a working agent moves to its next tool line and uses a little
// more context, some of its subagents change tool. Nothing else changes, so
// nothing leaves the deck or an open card.
func (s *Script) steady(e *sessions.Entry, r *rand.Rand, now time.Time) bool {
	if e.A.Status != model.Running {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	if e.A.Activity == nil || r.Intn(5) < 3 {
		act := s.next(e.A.ID, r)
		e.A.Activity = &act
		e.MarkActive(now)
		grow := int64(400 + r.Intn(2000))
		e.A.Tokens.Output += grow / 8
		e.A.Tokens.CacheRead += grow * 4
		// Stops short of full: a long shoot never ends on "100% ctx".
		e.A.Context.Used = max(e.A.Context.Used, min(e.A.Context.Used+grow, e.A.Context.Window*9/10))
		e.A.CostUSD += float64(grow) * 0.000004
		changed = true
	}
	// A fresh list each time: the one sent out already is not touched.
	subs := slices.Clone(e.A.Subagents)
	for i := range subs {
		key := e.A.ID + "/" + subs[i].ID
		tools := s.subs[key]
		if len(tools) < 2 || r.Intn(5) != 0 {
			continue
		}
		s.step[key]++
		subs[i].Tool = tools[s.step[key]%len(tools)]
		changed = true
	}
	e.A.Subagents = subs
	return changed
}

// next is the agent's next tool line: its own list in order, else any of
// the usual ones. The caller holds s.mu.
func (s *Script) next(id string, r *rand.Rand) model.Activity {
	own := s.acts[id]
	if len(own) == 0 {
		return activities[r.Intn(len(activities))]
	}
	act := own[s.step[id]%len(own)]
	s.step[id]++
	return act
}

// holdStill sets the agent's last activity to the fixture's time ago,
// counted from now.
func (s *Script) holdStill(e *sessions.Entry, now time.Time) bool {
	ago, ok := s.ago[e.A.ID]
	if !ok {
		return false
	}
	e.A.LastActive = now.Add(-ago)
	return true
}

// What reached a simulated agent's terminal, as memory.Terminal shows it.
const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	enter      = "<Enter>"
	escape     = "<Escape>"
)

// Heard is how a simulated agent takes what the deck typed into its
// terminal (typed, as memory.Terminal.Got gives it), at now:
//
//   - a prompt (a paste, then Enter): a working agent's own queue takes it;
//     any other starts working on it;
//   - Esc: its turn ends where it is, its subagents gone;
//   - an answer's key: an agent the answer sent back to work starts its own
//     work again, from the top.
func (s *Script) Heard(typed string, now time.Time) sessions.Report {
	return heard{s: s, typed: typed, now: now}
}

type heard struct {
	s     *Script
	typed string
	now   time.Time
}

func (h heard) Apply(e *sessions.Entry) bool {
	if text, ok := strings.CutPrefix(h.typed, pasteStart); ok && strings.HasSuffix(text, pasteEnd+enter) {
		text = strings.TrimSuffix(text, pasteEnd+enter)
		if e.A.Status == model.Running {
			e.A.LastPrompt = text
			return true
		}
		e.Apply(agent.Working)
		e.A.Waiting, e.A.LastPrompt = nil, text
		return true
	}
	if h.typed == escape {
		e.Apply(agent.Done)
		e.A.Subagents = nil
		return true
	}
	if e.A.Status != model.Running {
		return false
	}
	act := activities[0]
	h.s.mu.Lock()
	if own := h.s.acts[e.A.ID]; len(own) > 0 { // back to its own work, from the top
		act, h.s.step[e.A.ID] = own[0], 1
	}
	h.s.mu.Unlock()
	e.A.Activity = &act
	e.MarkActive(h.now)
	return true
}
