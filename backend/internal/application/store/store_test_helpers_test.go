package store

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// fileAt keeps a test store's agents in the file at path, as the deck does.
func fileAt(path string) repository.AgentRepository { return filestore.AgentFile{Path: path} }

// snapshotOf is the deck's state of s, as the read model builds it, with
// the sources set gives it.
func snapshotOf(s *Store, set ...func(*deck.Model)) model.State {
	m := deck.New(s)
	for _, f := range set {
		f(m)
	}
	return m.Snapshot()
}
