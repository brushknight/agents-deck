// Package pets keeps the agents' pets in pets.json in the data folder and
// reads Agent pets' settings from config.json; the rules of the game are in
// domain/pets. Agent pets is on unless config.json says "pets": {"on":
// false} (or the older "pets": false). pets.json is written through
// filestore (atomic, mode 0600), and a file that can't be read is set aside,
// never read as no pets.
package pets

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// The rules, under the names this package has always had (domain/pets).
const (
	FirstLevel = pets.FirstLevel
	Growth     = pets.Growth
	HatAt      = pets.HatAt
	CrackAt    = pets.CrackAt
	HeartFood  = pets.HeartFood
	MaxHearts  = pets.MaxHearts
	HeartEvery = pets.HeartEvery
	WeakAfter  = pets.WeakAfter
	SleepAfter = pets.SleepAfter

	Egg    = pets.Egg
	Baby   = pets.Baby
	Kid    = pets.Kid
	Grown  = pets.Grown
	Strong = pets.Strong
	Mighty = pets.Mighty
	Legend = pets.Legend

	Fed    = pets.Fed
	Hungry = pets.Hungry
	Weak   = pets.Weak
	Asleep = pets.Asleep

	MinFirstLevel = pets.MinFirstLevel
	MaxFirstLevel = pets.MaxFirstLevel
	MinStep       = pets.MinStep
	MaxStep       = pets.MaxStep

	AlwaysOn = pets.AlwaysOn
)

var (
	Names   = pets.Names
	PetHats = pets.PetHats

	// ErrNotReady is Hatch on a pet that isn't an egg waiting to hatch.
	ErrNotReady = pets.ErrNotReady
)

// Config is Agent pets in config.json: "pets": {"on": true, "firstLevel":
// 50000, "step": 1.25} (pets.Config).
type Config pets.Config

// Check says what is wrong with the level settings, if anything.
func (c Config) Check() error { return pets.Config(c).Check() }

// Threshold is the food a pet needs to reach level n.
func (c Config) Threshold(n int) int64 { return pets.Config(c).Threshold(n) }

// LevelOf is the level for the food eaten so far, and the food that
// reaches the next one.
func (c Config) LevelOf(ate int64) (level int, next int64) { return pets.Config(c).LevelOf(ate) }

// Sight is what the book needs to know about an agent at one look.
type Sight = pets.Sight

// Defaults is Agent pets on, with the default levels.
func Defaults() Config { return Config(pets.Defaults()) }

// ConfigOf reads config.json's "pets", on while pets.AlwaysOn.
func ConfigOf(v any) Config { return Config(pets.ConfigOf(v)) }

// Stored reads config.json's "pets", "on" as written.
func Stored(v any) Config { return Config(pets.Stored(v)) }

// Threshold is the food for level n with the default levels.
func Threshold(n int) int64 { return pets.Threshold(n) }

// LevelOf is the level for the food eaten, with the default levels.
func LevelOf(ate int64) (level int, next int64) { return pets.LevelOf(ate) }

// StageOf names the stage of a level.
func StageOf(level int) string { return pets.StageOf(level) }

// Food counts input and output tokens.
func Food(t model.Tokens) int64 { return pets.Food(t) }

func mysteryHat(id string) *model.Hat { return pets.MysteryHat(id) }

// Book holds every agent's pet, kept in pets.json.
type Book struct {
	Path   string        // pets.json; "" keeps them in memory (demo, tests)
	Config func() Config // Agent pets and its levels; nil: on, with the default levels

	mu   sync.Mutex
	herd *pets.Herd // nil until loaded
	now  func() time.Time
}

// Open reads pets.json (best effort) and returns its book.
func Open(path string, config func() Config) *Book {
	b := &Book{Path: path, Config: config}
	b.load()
	return b
}

func (b *Book) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// load reads pets.json once, under b.mu (or before the book is shared).
func (b *Book) load() *pets.Herd {
	if b.herd != nil {
		return b.herd
	}
	var saved map[string]*pets.Pet
	if b.Path != "" && filestore.ReadJSON(b.Path, &saved) == nil && saved != nil { // else none yet, or set aside (filestore logs it)
		b.herd = pets.NewHerd(saved)
	} else {
		b.herd = pets.NewHerd(nil)
	}
	return b.herd
}

// settings are the settings of one look, under b.mu.
func (b *Book) settings() pets.Config {
	if b.Config != nil {
		return pets.Config(b.Config())
	}
	return pets.Defaults()
}

// Feed looks at every agent on the deck (pets.Herd.Feed). It reports
// whether anything a viewer sees changed.
func (b *Book) Feed(agents []Sight) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.load().Feed(b.clock(), b.settings(), agents)
}

// Hatch hatches an agent's egg that is ready, once someone has seen it, and
// saves pets.json. ErrNotReady when there is no such egg, or while pets are
// off.
func (b *Book) Hatch(id string) error {
	b.mu.Lock()
	err := b.load().Hatch(b.clock(), b.settings(), id)
	b.mu.Unlock()
	if err != nil {
		return err
	}
	return b.Save()
}

// View is an agent's pet as the API shows it, nil while pets are off.
func (b *Book) View(a model.Agent) *model.Pet {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.load().View(b.clock(), b.settings(), a)
}

// PetOf is View: the book is the deck's pets source.
func (b *Book) PetOf(a model.Agent) *model.Pet { return b.View(a) }

// Save writes pets.json when something changed since the last save. It
// writes under the book's lock, so two saves can't land out of order, and a
// save that fails leaves the book dirty for the next one.
func (b *Book) Save() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Path == "" || b.herd == nil || !b.herd.Dirty {
		return nil
	}
	data, err := json.MarshalIndent(b.herd.Pets, "", " ")
	if err != nil {
		return err
	}
	if err := filestore.Write(b.Path, append(data, '\n')); err != nil {
		return err
	}
	b.herd.Dirty = false
	return nil
}

// Follow feeds the pets after every change on the deck (and once a minute,
// so the clocks are saved), saving pets.json a moment later. sub is
// store.Subscribe, look lists the agents. It returns when stop closes.
func (b *Book) Follow(sub func() (<-chan struct{}, func()), look func() []Sight, touch func(), stop <-chan struct{}) {
	ch, cancel := sub()
	defer cancel()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if b.Feed(look()) && touch != nil {
			touch() // a meal: screens see the new numbers
		}
		_ = b.Save()
		select {
		case <-ch:
		case <-tick.C:
		case <-stop:
			return
		}
	}
}

// Settings reads Agent pets (config.json "pets", on by default), reading
// the file again only when it changes.
func Settings(config string) func() Config {
	var mu sync.Mutex
	var mtime time.Time
	var size int64 = -1
	c := Defaults()
	return func() Config {
		mu.Lock()
		defer mu.Unlock()
		st, err := os.Stat(config)
		if err != nil {
			mtime, size, c = time.Time{}, -1, Defaults()
			return c
		}
		if st.ModTime().Equal(mtime) && st.Size() == size {
			return c
		}
		mtime, size = st.ModTime(), st.Size()
		var f map[string]any
		data, _ := os.ReadFile(config)
		_ = json.Unmarshal(data, &f)
		c = ConfigOf(f["pets"])
		return c
	}
}
