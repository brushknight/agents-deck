// Package resultfile is the query for one file from an agent's folder, on
// whichever machine it runs, to copy to the machine you are on.
package resultfile

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// ResultFileQuery asks for the file at Path inside agent AgentID's folder.
// It needs act: a file holds more than the deck shows.
type ResultFileQuery struct {
	AgentID string
	Path    string
	Caller  access.Caller // set by the transport
}

func (ResultFileQuery) Name() string            { return "GET /v1/agents/{id}/result/file" }
func (ResultFileQuery) Need() access.Scope      { return access.Act }
func (ResultFileQuery) Surface() access.Surface { return access.Network }
func (c ResultFileQuery) By() access.Caller     { return c.Caller }
func (c ResultFileQuery) Agent() string         { return c.AgentID }

// Unlocked: a read never waits for the agent, nor holds it.
func (ResultFileQuery) Unlocked() {}
