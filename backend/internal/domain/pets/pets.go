// Package pets holds the rules of Agent pets: every agent on the deck has a
// little pet that hatches from an egg, eats the agent's tokens (input plus
// output, not cache reads), grows a level at a time and gets hungry when it
// is left alone. Nothing here asks a model: food is the token count the deck
// already reads, and the rest is arithmetic on a clock the caller passes
// in. An egg that has eaten enough waits, ready, until someone opens its
// agent and sees it hatch (Herd.Hatch). Where the pets are kept, and where
// their settings are read, is infrastructure/pets's business.
package pets

import (
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The numbers of the game.
const (
	FirstLevel  = 50_000         // food for level 1 by default: the egg is ready to hatch
	Growth      = 1.25           // by default each level needs 1.25 times the food of the one before
	HatAt       = 5              // the mystery hat shows from this level on (a kid)
	CrackAt     = 30_000         // the egg shows cracks from here (the web draws it from Ate)
	HeartFood   = 20_000         // food that brings back one heart
	MaxHearts   = 4              // a fed pet has all four
	HeartEvery  = 12 * time.Hour // one heart drops per 12 h without food while the agent is idle
	WeakAfter   = 72 * time.Hour // weak: no hearts left and three days without food
	SleepAfter  = 7 * 24 * time.Hour
	ForgetAfter = 30 * 24 * time.Hour // a pet whose agent left the deck is dropped after this
)

// Stages and moods, as the API spells them.
const (
	Egg    = "egg"
	Baby   = "baby"
	Kid    = "kid"
	Grown  = "grown"
	Strong = "strong"
	Mighty = "mighty"
	Legend = "legend"

	Fed    = "fed"
	Hungry = "hungry"
	Weak   = "weak"
	Asleep = "asleep" // hibernating
)

// Names a pet may get when it hatches: short and made up.
var Names = []string{"Nib", "Pip", "Bix", "Tup", "Mox", "Zib", "Fen", "Kip", "Lumo", "Tiko",
	"Wobs", "Quill", "Sprig", "Nubs", "Pogo", "Jot", "Fizz", "Tock", "Miso", "Dabs",
	"Rumi", "Pell", "Yuzu", "Bop", "Gus", "Ollo", "Taffy", "Zuzu", "Koda", "Plum"}

// PetHats are the hats a pet may find when it hatches: the deck's hat shapes
// plus one only pets wear. The project hats (hats.Shapes) don't change.
var PetHats = append(append([]string{}, hats.Shapes...), "devil horns")

// ErrNotReady is Hatch on a pet that isn't an egg waiting to hatch.
var ErrNotReady = errors.New("this pet isn't an egg ready to hatch")

// Config is Agent pets in config.json: "pets": {"on": true, "firstLevel":
// 50000, "step": 1.25}. The older "pets": true is on with the defaults.
type Config struct {
	On         bool    `json:"on"`
	FirstLevel int64   `json:"firstLevel"` // tokens for level 1 (the egg is ready to hatch)
	Step       float64 `json:"step"`       // each level needs this many times the tokens of the one before
}

// The limits of the level settings.
const (
	MinFirstLevel = 1_000
	MaxFirstLevel = 100_000_000
	MinStep       = 1.05
	MaxStep       = 3.0
)

// AlwaysOn: Agent pets can't be turned off for now. The setting is still
// read and written ("pets": {"on": false} stays in config.json), but the
// effective value is on; false brings the switch back.
const AlwaysOn = true

// Defaults is Agent pets on (it is opt-out), with the default levels.
func Defaults() Config { return Config{On: true, FirstLevel: FirstLevel, Step: Growth} }

// ConfigOf reads config.json's "pets" (true, false, an object or nothing:
// on unless it says off); a level setting outside the limits falls back to
// its default. While AlwaysOn, On is always true: Stored reads what the
// file says.
func ConfigOf(v any) Config {
	c := Stored(v)
	if AlwaysOn {
		c.On = true
	}
	return c
}

// Stored is ConfigOf as config.json has it, "on" as written.
func Stored(v any) Config {
	c := Defaults()
	switch v := v.(type) {
	case bool:
		c.On = v
	case map[string]any:
		if on, ok := v["on"].(bool); ok {
			c.On = on
		}
		if n, ok := v["firstLevel"].(float64); ok && n >= MinFirstLevel && n <= MaxFirstLevel {
			c.FirstLevel = int64(n)
		}
		if n, ok := v["step"].(float64); ok && n >= MinStep && n <= MaxStep {
			c.Step = n
		}
	}
	return c
}

// Ignored says which level settings in config.json's "pets" Stored leaves
// out because they are outside the limits, one line each, in the words
// the API refuses them with (none: nil).
func Ignored(v any) []string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	if n, ok := m["firstLevel"].(float64); ok && (n < MinFirstLevel || n > MaxFirstLevel) {
		out = append(out, fmt.Sprintf("pets.firstLevel %g is ignored: it must be %d to %d tokens, so the default %d is used", n, MinFirstLevel, MaxFirstLevel, FirstLevel))
	}
	if n, ok := m["step"].(float64); ok && (n < MinStep || n > MaxStep) {
		out = append(out, fmt.Sprintf("pets.step %g is ignored: it must be %g to %g, so the default %g is used", n, MinStep, MaxStep, Growth))
	}
	return out
}

// Check says what is wrong with the level settings, if anything.
func (c Config) Check() error {
	if c.FirstLevel < MinFirstLevel || c.FirstLevel > MaxFirstLevel {
		return fmt.Errorf("firstLevel must be %d to %d tokens", MinFirstLevel, MaxFirstLevel)
	}
	if math.IsNaN(c.Step) || c.Step < MinStep || c.Step > MaxStep {
		return fmt.Errorf("step must be %g to %g", MinStep, MaxStep)
	}
	return nil
}

// Threshold is the food a pet needs to reach level n; level 0 starts at 0.
func (c Config) Threshold(n int) int64 {
	if n < 1 {
		return 0
	}
	return int64(math.Round(float64(c.FirstLevel) * math.Pow(c.Step, float64(n-1))))
}

// LevelOf is the level for the food eaten so far, and the food that reaches
// the next one.
func (c Config) LevelOf(ate int64) (level int, next int64) {
	for level < 1000 {
		next = c.Threshold(level + 1)
		if ate < next {
			return level, next
		}
		level++
	}
	return level, next
}

// Threshold is Config.Threshold with the default levels.
func Threshold(n int) int64 { return Defaults().Threshold(n) }

// LevelOf is Config.LevelOf with the default levels.
func LevelOf(ate int64) (level int, next int64) { return Defaults().LevelOf(ate) }

// StageOf names the stage of a level.
func StageOf(level int) string {
	switch {
	case level < 1:
		return Egg
	case level < 5:
		return Baby
	case level < 10:
		return Kid
	case level < 20:
		return Grown
	case level < 30:
		return Strong
	case level < 40:
		return Mighty
	}
	return Legend
}

// Pet is one agent's pet as it is kept between runs (pets.json).
type Pet struct {
	Name      string    `json:"name,omitempty"` // "" while an egg
	HatchedAt time.Time `json:"hatchedAt,omitzero"`
	Ate       int64     `json:"ate"`
	// Level is the highest level it reached, so a change of the level
	// settings never takes one away. Hat is the mystery hat it hatched with.
	Level int        `json:"level,omitempty"`
	Hat   *model.Hat `json:"hat,omitempty"`
	// Session and Seen: the agent's session and its input plus output
	// tokens at the last look. Food is what Seen grew by; a total that
	// drops (a transcript read again after a restart) feeds nothing until
	// it passes Seen again, and a new session starts Seen over.
	Session string `json:"session,omitempty"`
	Seen    int64  `json:"seen"`
	// Hearts after its last meal, and food towards the next heart.
	Hearts int   `json:"hearts"`
	Credit int64 `json:"credit,omitempty"`
	// Starve: how long it has been idle, with nothing asked, since its last
	// meal. It grows only while Ticking, from Clock on.
	Starve  time.Duration `json:"starve"`
	Ticking bool          `json:"ticking,omitempty"`
	Clock   time.Time     `json:"clock"`
	// Last: when its agent was last on the deck.
	Last time.Time `json:"last"`

	shown string // hearts and mood at the last look, to tell screens when they change
}

// Sight is what the herd needs to know about an agent at one look.
type Sight struct {
	ID      string
	Session string
	Tokens  model.Tokens
	Status  model.Status
}

// Food counts input and output tokens; cache reads and writes are the same
// context read again, so they don't feed it.
func Food(t model.Tokens) int64 { return t.Input + t.Output }

// ticks: the hunger clock runs while the agent is idle (or ended) and asks
// nothing; it stops while it works and while it waits on you.
func ticks(s model.Status) bool {
	return s != model.Running && s != model.Starting && s != model.Waiting
}

// Herd is every agent's pet, by agent id. Each look passes the time and
// the settings in; the herd itself keeps no clock and no file.
type Herd struct {
	// Pets is every pet, as it is kept between runs.
	Pets map[string]*Pet
	// Dirty: something to keep changed since the pets were last kept.
	Dirty bool

	wasOn bool
	cfg   Config // as of the last look
}

// NewHerd is a herd of the pets kept (nil: none yet). An entry kept as
// nothing (pets.json "<id>": null) is no pet: the agent gets a fresh egg, as
// if the entry weren't there, and the next save leaves it out.
func NewHerd(kept map[string]*Pet) *Herd {
	if kept == nil {
		kept = map[string]*Pet{}
	}
	for id, p := range kept {
		if p == nil {
			delete(kept, id)
		}
	}
	return &Herd{Pets: kept}
}

// on takes the settings of a look and says whether pets are on. Time with
// pets off, or with the service stopped, doesn't count: when they come on,
// every clock restarts now.
func (h *Herd) on(now time.Time, cfg Config) bool {
	h.cfg = cfg
	on := cfg.On
	if on && !h.wasOn {
		for _, p := range h.Pets {
			p.Clock = now
		}
	}
	h.wasOn = on
	return on
}

// Feed looks at every agent on the deck: food goes to their pets, hunger
// clocks start and stop with their status, and pets of agents gone for a
// month are dropped. It reports whether anything a viewer sees changed.
func (h *Herd) Feed(now time.Time, cfg Config, agents []Sight) bool {
	if !h.on(now, cfg) {
		return false
	}
	seen := map[string]bool{}
	changed := false
	for _, s := range agents {
		seen[s.ID] = true
		p := h.Pets[s.ID]
		if p == nil {
			p = &Pet{Hearts: MaxHearts, Session: s.Session, Clock: now, Ticking: ticks(s.Status)}
			h.Pets[s.ID], h.Dirty = p, true
		}
		p.Last = now
		if p.Ticking {
			p.Starve += now.Sub(p.Clock)
		}
		p.Clock = now
		if t := ticks(s.Status); t != p.Ticking {
			p.Ticking, h.Dirty = t, true
		}
		if s.Session != p.Session {
			p.Session, p.Seen = s.Session, 0
		}
		total := Food(s.Tokens)
		if total > p.Seen {
			food := total - p.Seen
			p.Seen = total
			h.eat(s.ID, p, food)
			changed = true
		} else if p.Name != "" && p.Hat == nil {
			h.grow(s.ID, p) // hatched before mystery hats
			h.Dirty = true
		}
		n := hearts(p.Hearts, p.Starve)
		if shown := mood(n, p.Starve) + string(rune('0'+n)); shown != p.shown {
			changed = changed || p.shown != ""
			p.shown = shown
		}
	}
	for id, p := range h.Pets {
		if !seen[id] && now.Sub(p.Last) > ForgetAfter {
			delete(h.Pets, id)
			h.Dirty = true
		}
	}
	return changed
}

// eat gives a pet food: any meal wakes it to at least two hearts, every 20k
// tokens bring one more back, and a hatched pet grows. An egg doesn't hatch
// by itself: it gets ready and waits for Hatch, eating all the while.
func (h *Herd) eat(id string, p *Pet, food int64) {
	n := max(hearts(p.Hearts, p.Starve), 2)
	p.Credit += food
	for p.Credit >= HeartFood && n < MaxHearts {
		n++
		p.Credit -= HeartFood
	}
	if n >= MaxHearts {
		p.Credit = 0
	}
	p.Hearts, p.Starve, p.Ate = n, 0, p.Ate+food
	if p.Name != "" {
		h.grow(id, p)
	}
	h.Dirty = true
}

// grow raises a hatched pet's level to what it has eaten (never lower), and
// gives a pet that hatched before mystery hats its hat.
func (h *Herd) grow(id string, p *Pet) {
	lv, _ := h.cfg.LevelOf(p.Ate)
	p.Level = max(p.Level, lv, 1)
	if p.Hat == nil {
		p.Hat = MysteryHat(id)
	}
}

// ready: an egg that has eaten enough for level 1.
func (h *Herd) ready(p *Pet) bool {
	return p.Name == "" && p.Ate >= h.cfg.Threshold(1)
}

// Hatch hatches an agent's egg that is ready, once someone has seen it: it
// gets its name, its level and its mystery hat. ErrNotReady when there is
// no such egg, or while pets are off.
func (h *Herd) Hatch(now time.Time, cfg Config, id string) error {
	p := h.Pets[id]
	if !h.on(now, cfg) || p == nil || !h.ready(p) {
		return ErrNotReady
	}
	p.Name, p.HatchedAt = h.pickName(id), now.UTC()
	h.grow(id, p)
	h.Dirty = true
	return nil
}

// MysteryHat rolls a pet's hat from its agent's id, once, when it hatches.
func MysteryHat(id string) *model.Hat {
	h := fnv.New32a()
	_, _ = h.Write([]byte("pet hat " + id))
	v := h.Sum32()
	return &model.Hat{Shape: PetHats[v%uint32(len(PetHats))], Color: hats.Colors[(v>>8)%uint32(len(hats.Colors))]}
}

// pickName picks a name from the agent's id, skipping names other pets have.
func (h *Herd) pickName(id string) string {
	f := fnv.New32a()
	_, _ = f.Write([]byte(id))
	start := int(f.Sum32() % uint32(len(Names)))
	taken := map[string]bool{}
	for _, p := range h.Pets {
		taken[p.Name] = true
	}
	for i := range Names {
		if n := Names[(start+i)%len(Names)]; !taken[n] {
			return n
		}
	}
	return Names[start]
}

func hearts(after int, starve time.Duration) int {
	return max(0, after-int(starve/HeartEvery))
}

func mood(h int, starve time.Duration) string {
	switch {
	case starve >= SleepAfter:
		return Asleep
	case h == 0 && starve >= WeakAfter:
		return Weak
	case h <= 2:
		return Hungry
	}
	return Fed
}

// View is an agent's pet as the API shows it, nil while pets are off. An
// agent the herd hasn't seen yet has a fresh egg.
func (h *Herd) View(now time.Time, cfg Config, a model.Agent) *model.Pet {
	if !h.on(now, cfg) {
		return nil
	}
	p := h.Pets[a.ID]
	if p == nil {
		p = &Pet{Hearts: MaxHearts}
	}
	starve := p.Starve
	if p.Ticking && !p.Clock.IsZero() {
		starve += now.Sub(p.Clock)
	}
	n := hearts(p.Hearts, starve)
	v := &model.Pet{Name: p.Name, Ate: p.Ate, Hearts: n, Mood: mood(n, starve), HatchedAt: p.HatchedAt}
	if p.Name == "" {
		v.NextAt, v.Ready = h.cfg.Threshold(1), h.ready(p)
	} else {
		lv, _ := h.cfg.LevelOf(p.Ate)
		v.Level = max(p.Level, lv, 1)
		v.LevelFrom, v.NextAt = h.cfg.Threshold(v.Level), h.cfg.Threshold(v.Level+1)
		if v.Level >= HatAt && p.Hat != nil {
			v.Hat = &model.PetHat{Shape: p.Hat.Shape, Color: p.Hat.Color}
		}
	}
	v.Stage = StageOf(v.Level)
	return v
}
