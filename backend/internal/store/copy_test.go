package store

import (
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/model"
)

// A copy someone reads without the lock keeps its own question and options
// while the daemon changes the agent's under the lock. Run it with -race.
func TestCopiesOwnTheirQuestion(t *testing.T) {
	s := New("", "test", "0")
	s.Add(&Entry{A: model.Agent{ID: "a1", Status: model.Waiting, Waiting: &model.Prompt{ID: "p1", Kind: "question",
		Options: []model.Option{{Key: "1", Label: "red"}, {Key: "2", Label: "blue"}}}}})
	e, _ := s.Get("a1")
	snap := s.Snapshot()
	list := s.Entries()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			s.Update("a1", func(e *Entry) bool {
				e.A.Waiting.Title = "changed"
				e.A.Waiting.Options[0].Label = "green"
				e.A.Waiting.Options = append(e.A.Waiting.Options[:1], model.Option{Key: "3", Label: "pink"})
				return true
			})
		}
	}()
	for range 100 {
		for _, w := range []*model.Prompt{e.A.Waiting, snap.Agents[0].Waiting, list[0].A.Waiting} {
			if w.Title != "" || w.Options[0].Label != "red" || w.Options[1].Label != "blue" {
				t.Fatalf("a copy changed: %+v", w)
			}
		}
	}
	wg.Wait()
}
