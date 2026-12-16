package agentstart

import "github.com/brushknight/agents-deck/backend/internal/domain/access"

// LocalStartCommand starts a new agent from this computer (agentctl new and
// agentctl sim: POST /local/agents on the unix socket), with every option
// the CLI has, the simulated agents' too. It works on this computer only.
type LocalStartCommand struct {
	Folder   string
	Title    string
	Tool     string        // as the CLI gave it: claude, codex, gemini, opencode, shell or sim; "" for claude
	Account  string        // the Claude account; "" for the default
	Speed    float64       // a simulated agent's speed
	Patience int           // a simulated agent's seconds before it answers its own prompts
	Caller   access.Caller // set by the transport
}

func (LocalStartCommand) Name() string            { return "POST /local/agents" }
func (LocalStartCommand) Need() access.Scope      { return access.Admin }
func (LocalStartCommand) Surface() access.Surface { return access.Local }
func (c LocalStartCommand) By() access.Caller     { return c.Caller }
