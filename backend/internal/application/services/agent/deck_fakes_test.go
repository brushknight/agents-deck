package agent

import (
	"errors"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
)

// fakeStash is the magic trick's state, in memory.
type fakeStash struct {
	mu                    sync.Mutex
	on                    bool
	giver, receiver       string
	holder                string
	held, shows, giverHas []string
	expired               int
}

func (f *fakeStash) Settings() (bool, string, string) { return f.on, f.giver, f.receiver }
func (f *fakeStash) Hold(holder string, ids []string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holder, f.held = holder, ids
	return true
}
func (f *fakeStash) GiverShows() []string { return f.giverHas }
func (f *fakeStash) Shows(ids []string)   { f.shows = ids }
func (f *fakeStash) Expire()              { f.expired++ }

// fakePets hatches one egg, a1's.
type fakePets struct{}

func (fakePets) Hatch(id string) error {
	switch id {
	case "a1":
		return nil
	case "b2":
		return pets.ErrNotReady
	}
	return errors.New("the pets file can't be written")
}

// fakeExtras is a controller that adds sessions, restores and hands over.
type fakeExtras struct{ calls []string }

func (f *fakeExtras) LiveJSON() any { return []string{"s1"} }
func (f *fakeExtras) AddLive(id string, slot int) error {
	f.calls = append(f.calls, "add "+id)
	return nil
}
func (f *fakeExtras) RestoreJSON(ids []string) any { return ids }
func (f *fakeExtras) Handoff(id, account string) (string, error) {
	f.calls = append(f.calls, "handoff "+id+" "+account)
	return id, nil
}
