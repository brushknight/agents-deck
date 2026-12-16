// Package scripted is the demo deck's session source: where a real deck
// reads what its agents do from Claude's hooks and transcripts, Codex's
// logs and the apps, the demo plays a fleet from a fixture. It reports
// through the same port (sessions.Report), so the deck around it is the
// real one: the store, the read model, the rules and the transports.
//
// A script plays three things: the fleet as it arrives (Fleet), what the
// fleet does as time passes (Tick), and how a simulated agent takes what
// the deck typed into its terminal (Heard).
package scripted

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

//go:embed fixture.json
var fixture []byte

// File is a dataset: a fleet in the shape of GET /v1/state (docs/protocol.md),
// with a few more keys that say how the demo plays it.
type File struct {
	Server model.Server `json:"server"` // only the name is used
	Steady bool         `json:"steady"` // see Script.Steady
	Agents []FileAgent  `json:"agents"`
}

// FileAgent is one agent of a dataset: an Agent as the API sends it, plus:
//
//   - "hat": the hat it wears (a hat picked by hand on a screen still wins);
//   - "lastActiveAgo", "statusAgo", "startedAgo": how long ago, counted from
//     the moment the service starts ("40s", "5m", "3h");
//   - "activities": the tool lines it goes through while it works, in order,
//     again and again;
//   - "subagents[].tools": the tools that subagent goes through.
type FileAgent struct {
	model.Agent
	Subagents     []FileSubagent   `json:"subagents"`
	LastActiveAgo string           `json:"lastActiveAgo"`
	StatusAgo     string           `json:"statusAgo"`
	StartedAgo    string           `json:"startedAgo"`
	Activities    []model.Activity `json:"activities"`
}

// FileSubagent is a subagent of a dataset.
type FileSubagent struct {
	model.Subagent
	Tools []string `json:"tools"`
}

// Builtin is the built-in fleet (fixture.json), played busy: its agents
// work, ask and finish now and then.
func Builtin() (*Script, error) {
	var f File
	if err := json.Unmarshal(fixture, &f); err != nil {
		return nil, err
	}
	s := newScript(f, lastActive)
	s.hats = map[string]model.Hat{} // the built-in fleet wears the usual hats, by folder
	s.Name = ""                     // and the deck keeps its own name
	return s, nil
}

// Parse reads a dataset file's bytes and checks what would show up broken
// on a screen or a board.
func Parse(raw []byte) (*Script, error) {
	var f File
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields() // a misspelled key would be dropped without a word
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}
	if err := f.check(); err != nil {
		return nil, err
	}
	return newScript(f, nil), nil
}

// check finds what would show up broken on a screen or a board.
func (f File) check() error {
	if len(f.Agents) == 0 {
		return fmt.Errorf("no agents")
	}
	seen := map[string]bool{}
	for i, a := range f.Agents {
		who := fmt.Sprintf("agent %d (%s)", i+1, a.ID)
		switch {
		case a.ID == "" || len(a.ID) > 12:
			return fmt.Errorf("%s: an id of 1 to 12 characters is needed", who)
		case seen[a.ID]:
			return fmt.Errorf("%s: the id is used twice", who)
		}
		seen[a.ID] = true
		switch a.Status {
		case model.Starting, model.Running, model.Waiting, model.Idle, model.Error, model.Exited:
		default:
			return fmt.Errorf("%s: unknown status %q", who, a.Status)
		}
		if (a.Status == model.Waiting) != (a.Waiting != nil) {
			return fmt.Errorf("%s: a waiting agent needs \"waiting\" (its prompt), and only a waiting agent has one", who)
		}
		if a.Waiting != nil && (a.Waiting.ID == "" || len(a.Waiting.Options) == 0) {
			return fmt.Errorf("%s: its prompt needs an id and options", who)
		}
		if a.Waiting != nil {
			for _, o := range a.Waiting.Options {
				if o.Key == "" || o.Label == "" {
					return fmt.Errorf("%s: every option of its prompt needs a key and a label (the deck answers by the label)", who)
				}
			}
		}
		if a.Hat != nil {
			if a.Hat.Shape == hats.None || a.Hat.Color == "" {
				return fmt.Errorf("%s: a hat needs a shape and a colour", who)
			}
			if err := hats.Validate(a.Hat.Shape, a.Hat.Color); err != nil {
				return fmt.Errorf("%s: %w", who, err)
			}
		}
		for _, v := range []string{a.LastActiveAgo, a.StatusAgo, a.StartedAgo} {
			if _, err := parseAgo(v); err != nil {
				return fmt.Errorf("%s: %w", who, err)
			}
		}
		subs := map[string]bool{}
		for _, s := range a.Subagents {
			if s.ID == "" || subs[s.ID] {
				return fmt.Errorf("%s: every subagent needs an id of its own", who)
			}
			subs[s.ID] = true
		}
	}
	return nil
}

func parseAgo(v string) (time.Duration, error) {
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a time ago (40s, 5m, 3h)", v)
	}
	return d, nil
}

// lastActive is how long ago each agent of the built-in fleet last sent or
// got a message (one is left unknown, as a new agent's would be).
var lastActive = map[string]time.Duration{
	"k3f9a2": 40 * time.Second, "h0m3l4": 4 * time.Minute, "d0cs1t": 3 * time.Hour, "t3st5a": 2 * time.Minute,
	"1nfr4t": 50 * time.Minute, "k8sn0d": time.Minute, "4uthfl": 6 * time.Minute, "h4ptic": 26 * time.Hour,
	"plug1n": 3 * time.Minute, "fw0t4x": 90 * time.Second,
	"r3l34s": 5 * time.Hour, "cl34nx": 2 * 24 * time.Hour,
}
