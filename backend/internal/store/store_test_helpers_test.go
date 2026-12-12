package store

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// fileAt keeps a test store's agents in the file at path, as the deck does.
func fileAt(path string) repository.AgentRepository { return filestore.AgentFile{Path: path} }
