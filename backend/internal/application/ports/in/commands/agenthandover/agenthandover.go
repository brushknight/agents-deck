// Package agenthandover is the commands that move a Claude agent from one
// machine of a workspace to another (multi-node, domain/move). The move
// is asked on the machine the agent moves to (MoveHereCommand, on this
// computer only); that machine then sends the others to the machine the
// agent leaves, over the node link, with who asked and their scope.
package agenthandover

import (
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// MoveHereCommand moves another machine's agent (<id>@<tag>) to this
// machine: POST /admin/v1/agents/{id}/handover, agentctl handover. On this
// computer only.
type MoveHereCommand struct {
	AgentID string
	Folder  string // the folder here; "" for its project's folder here
	Account string // the Claude account here; "" for the default
	Force   bool   // move even with work that isn't pushed
	// Yes: the person confirmed the folder; needed when Folder is "" (the
	// project's folder here, which the other machine's manifest names).
	Yes    bool
	Caller access.Caller
}

func (MoveHereCommand) Name() string            { return "POST /admin/v1/agents/{id}/handover" }
func (MoveHereCommand) Need() access.Scope      { return access.Admin }
func (MoveHereCommand) Surface() access.Surface { return access.Local }
func (c MoveHereCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the agent as the path has it.
func (c MoveHereCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.AgentID, 1) }

// ExportCommand: the machine an agent moves to asks the one it leaves
// for it (POST /v1/agents/<id>/handover/export over the node link): its
// conversation's manifest, once its Claude is stopped. Refused while its
// work isn't pushed, unless Force.
type ExportCommand struct {
	AgentID string
	Force   bool
	Caller  access.Caller
}

func (ExportCommand) Name() string            { return "node handover/export" }
func (ExportCommand) Need() access.Scope      { return access.Admin }
func (ExportCommand) Surface() access.Surface { return access.Network }
func (c ExportCommand) By() access.Caller     { return c.Caller }
func (c ExportCommand) Agent() string         { return c.AgentID }

// ReadCommand reads part of a file of a conversation being moved (POST
// /v1/agents/<id>/handover/read): a file by its place in the manifest, never
// by path, and only of an agent exported in the last few minutes.
type ReadCommand struct {
	AgentID string
	File    int
	Offset  int64
	Caller  access.Caller
}

func (ReadCommand) Name() string            { return "node handover/read" }
func (ReadCommand) Need() access.Scope      { return access.Admin }
func (ReadCommand) Surface() access.Surface { return access.Network }
func (c ReadCommand) By() access.Caller     { return c.Caller }
func (c ReadCommand) Agent() string         { return c.AgentID }

// Unlocked: reads only; the agent is stopped.
func (ReadCommand) Unlocked() {}

// DoneCommand: the agent runs on the machine it moved to (POST
// /v1/agents/<id>/handover/done): the one it left takes it off its deck.
type DoneCommand struct {
	AgentID string
	To, ID  string // where it runs now, and its id there (for the audit line)
	// Cancel: the move failed on the machine it was going to; the export
	// is dropped and the agent stays here, ended and resumable.
	Cancel bool
	Caller access.Caller
}

func (DoneCommand) Name() string            { return "node handover/done" }
func (DoneCommand) Need() access.Scope      { return access.Admin }
func (DoneCommand) Surface() access.Surface { return access.Network }
func (c DoneCommand) By() access.Caller     { return c.Caller }
func (c DoneCommand) Agent() string         { return c.AgentID }
