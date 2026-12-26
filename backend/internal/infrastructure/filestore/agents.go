package filestore

import (
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// AgentFile keeps the deck's agents in one JSON file (agents.json): a list
// of records, laid out with a one-space indent. A file that doesn't parse is
// set aside (ReadJSON) and Load says so.
type AgentFile struct{ Path string }

var _ repository.AgentRepository = AgentFile{}

// agentRecord is a record as agents.json has it. The keys and their order
// are the file's: the bookkeeping first, the agent last.
type agentRecord struct {
	SessionID  string        `json:"sessionId"`
	Transcript string        `json:"transcript"`
	TmuxName   string        `json:"tmuxName"`
	Sim        bool          `json:"sim,omitempty"`
	TitleSet   bool          `json:"titleSet,omitempty"`
	Account    string        `json:"account,omitempty"`
	AttnHome   int           `json:"attnHome,omitempty"`
	PromptN    int           `json:"promptN"`
	Form       *agent.Form   `json:"form,omitempty"`
	WorkDay    string        `json:"workDay,omitempty"`
	Worked     time.Duration `json:"worked,omitempty"`
	Rank       *int          `json:"rank,omitempty"`
	ProjectSet bool          `json:"projectSet,omitempty"`
	ProjectID  string        `json:"projectId,omitempty"`
	Agent      keptAgent     `json:"agent"`
}

// keptAgent leaves out the agent's fields the deck works out each time:
// these are shallower than the embedded ones of the same name, so they win,
// and being nil they are left out.
type keptAgent struct {
	model.Agent
	Stuck *bool `json:"stuck,omitempty"`
	Rank  *int  `json:"rank,omitempty"`
}

// Load reads every record; none on the first run (no file). A record
// without an id (null, {}) is skipped: no agent can be found by it.
func (f AgentFile) Load() ([]agent.Record, error) {
	var list []struct {
		agentRecord
		Agent model.Agent `json:"agent"`
	}
	if err := ReadJSON(f.Path, &list); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]agent.Record, 0, len(list))
	for _, r := range list {
		if r.Agent.ID == "" {
			continue // null, {} or a record without an id: not an agent
		}
		a := r.Agent
		a.Stuck, a.Rank = false, 0 // worked out, never kept
		out = append(out, agent.Record{Agent: a, SessionID: r.SessionID, Transcript: r.Transcript, TmuxName: r.TmuxName,
			Sim: r.Sim, TitleSet: r.TitleSet, Account: r.Account, AttnHome: r.AttnHome, PromptN: r.PromptN, Form: r.Form,
			WorkDay: r.WorkDay, Worked: r.Worked, Rank: r.Rank, ProjectSet: r.ProjectSet, ProjectID: r.ProjectID})
	}
	return out, nil
}

// Save writes records over the file in one step (Write).
func (f AgentFile) Save(records []agent.Record) error {
	list := make([]agentRecord, 0, len(records))
	for _, r := range records {
		list = append(list, agentRecord{SessionID: r.SessionID, Transcript: r.Transcript, TmuxName: r.TmuxName,
			Sim: r.Sim, TitleSet: r.TitleSet, Account: r.Account, AttnHome: r.AttnHome, PromptN: r.PromptN, Form: r.Form,
			WorkDay: r.WorkDay, Worked: r.Worked, Rank: r.Rank, ProjectSet: r.ProjectSet, ProjectID: r.ProjectID,
			Agent: keptAgent{Agent: r.Agent}})
	}
	b, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	return Write(f.Path, b)
}
