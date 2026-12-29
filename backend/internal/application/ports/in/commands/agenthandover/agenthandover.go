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
	Yes bool
	// Plan: move nothing; say what the move would do (the folder here, the
	// conversation's size) and every reason it would be refused that can
	// be known before (too big, no room here, work not pushed, the folder).
	Plan   bool
	Caller access.Caller
}

func (MoveHereCommand) Name() string            { return "POST /admin/v1/agents/{id}/handover" }
func (MoveHereCommand) Need() access.Scope      { return access.Admin }
func (MoveHereCommand) Surface() access.Surface { return access.Local }
func (c MoveHereCommand) By() access.Caller     { return c.Caller }

// Action is its audit action, with the agent as the path has it.
func (c MoveHereCommand) Action() string { return strings.Replace(c.Name(), "{id}", c.AgentID, 1) }

// PlanCommand: the machine an agent may move to asks the one it would
// leave what the move would carry (POST /v1/agents/<id>/handover/plan
// over the node link): its conversation's size and where its work stands
// in git. Nothing changes there.
type PlanCommand struct {
	AgentID string
	Caller  access.Caller
}

func (PlanCommand) Name() string            { return "node handover/plan" }
func (PlanCommand) Need() access.Scope      { return access.Admin }
func (PlanCommand) Surface() access.Surface { return access.Network }
func (c PlanCommand) By() access.Caller     { return c.Caller }
func (c PlanCommand) Agent() string         { return c.AgentID }

// Unlocked: reads only.
func (PlanCommand) Unlocked() {}

// ExportCommand: the machine an agent moves to asks the one it leaves
// for it (POST /v1/agents/<id>/handover/export over the node link): its
// Claude is stopped and its conversation packed into one archive. The
// answer says it is still packing until the archive is ready; the same
// machine asks again (Again) for the manifest. Refused while its work
// isn't pushed, unless Force.
type ExportCommand struct {
	AgentID string
	Force   bool
	// Again: only the export this machine asked for already, as it stands
	// now; never a new one.
	Again bool
	// Archive: the machine asking reads the conversation as one archive.
	// Without it (a machine from before the archive) the export is refused
	// before anything stops.
	Archive bool
	Caller  access.Caller
}

func (ExportCommand) Name() string            { return "node handover/export" }
func (ExportCommand) Need() access.Scope      { return access.Admin }
func (ExportCommand) Surface() access.Surface { return access.Network }
func (c ExportCommand) By() access.Caller     { return c.Caller }
func (c ExportCommand) Agent() string         { return c.AgentID }

// ReadCommand reads part of the archive of a conversation being moved
// (POST /v1/agents/<id>/handover/read): by its offset, never by a path,
// and only of an agent exported in the last few minutes.
type ReadCommand struct {
	AgentID string
	Offset  int64
	// Max is the most bytes the part may have (handover.ChunkOf; 0: the
	// default part of a machine from before sizes).
	Max    int
	Caller access.Caller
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
