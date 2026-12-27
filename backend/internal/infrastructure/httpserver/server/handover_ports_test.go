package server

import (
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/gitwork"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/sessionfiles"
)

// The production adapters are the handover's ports, every method of them.
var (
	_ agentsvc.SessionFiles = sessionfiles.Files{}
	_ agentsvc.GitWork      = gitwork.Git{}
	_ agentsvc.HandedAway   = (*awayFile)(nil)
)
