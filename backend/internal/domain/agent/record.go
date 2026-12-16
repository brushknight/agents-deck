package agent

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Record is an agent as the deck keeps it between runs: its view (the
// fields the deck works out each time, Stuck and Rank, aren't kept) and the
// bookkeeping that outlives a restart. What a run learns again (transcript
// offsets, the handles of other apps, the "Needs you" grid's timers) is not
// in it.
type Record struct {
	Agent      model.Agent
	SessionID  string // Claude session uuid
	Transcript string // Claude JSONL path, learned from hooks
	TmuxName   string
	Sim        bool   // simulated agent (agentctl sim)
	TitleSet   bool   // the user named it (-t): never auto-renamed
	Account    string // the Claude account the deck started it in
	AttnHome   int    // its last spot on the "Needs you" grid (1..16, 0 = none)
	PromptN    int    // the last prompt id given ("p<n>")
	Form       *Form  // the open question form
	WorkDay    string // YYYY-MM-DD, this computer's clock
	Worked     time.Duration
	Rank       *int   // nil: the default rank
	ProjectSet bool   // its project was set by hand or by an agent
	ProjectID  string // …then "" is no project
}

// FirstStatus is the status an agent the deck starts has before anything
// reports on it: a shell is idle at once, an agent is starting.
func FirstStatus(tool string) model.Status {
	if tool == "shell" {
		return model.Idle
	}
	return model.Starting
}
