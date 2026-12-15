package store

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"

// An entry's session parts are the sessions port's (sessions.Session); these
// names keep every caller as it was.
type (
	Session        = sessions.Session
	TmuxSession    = sessions.TmuxSession
	OrcaSession    = sessions.OrcaSession
	HerdrSession   = sessions.HerdrSession
	CmuxSession    = sessions.CmuxSession
	TranscriptTail = sessions.TranscriptTail
)

// Tmux, Orca, Herdr and Cmux build an entry's session (sessions.Tmux, …).
var (
	Tmux  = sessions.Tmux
	Orca  = sessions.Orca
	Herdr = sessions.Herdr
	Cmux  = sessions.Cmux
)
