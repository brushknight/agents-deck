package store

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
)

// recordOf is what the repository keeps of e: copies, so the save can run
// without the store's lock. Call it with the lock held.
func recordOf(e *sessions.Entry) agent.Record {
	c := Copy(e)
	if c.Rank != nil {
		n := *c.Rank
		c.Rank = &n
	}
	return agent.Record{Agent: c.A, SessionID: c.SessionID, Transcript: c.Transcript, TmuxName: c.TmuxName,
		Sim: c.Sim, TitleSet: c.TitleSet, Account: c.Account, AttnHome: c.AttnHome, PromptN: c.PromptN, Form: c.Form,
		WorkDay: c.WorkDay, Worked: c.Worked, Rank: c.Rank, ProjectSet: c.ProjectSet, ProjectID: c.ProjectID}
}

// fromRecord is the entry of a kept agent, with nothing of this run yet.
func fromRecord(r agent.Record) *sessions.Entry {
	return &sessions.Entry{A: r.Agent, SessionID: r.SessionID, Transcript: r.Transcript, Session: sessions.Tmux(r.TmuxName),
		Sim: r.Sim, TitleSet: r.TitleSet, Account: r.Account, AttnHome: r.AttnHome, PromptN: r.PromptN, Form: r.Form,
		WorkDay: r.WorkDay, Worked: r.Worked, Rank: r.Rank, ProjectSet: r.ProjectSet, ProjectID: r.ProjectID}
}
