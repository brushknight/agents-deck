package apperrors

// The words a route answers a body it can't take with, and the limits they
// name. The web API's handlers, Deck Link's commands and MCP's tools read
// the same bodies, so they say the same words; each transport keeps its own
// table from an error to its answer.
const (
	BadJSON           = "bad json"
	ModeHelp          = `"mode" is now, interrupt, queue or type`
	InterruptModeHelp = `"interrupt": true goes with "mode": "interrupt" only`
	OrderBodyHelp     = "body must be {\"ids\": [...]}"
	MoveBodyHelp      = "body must be {\"slot\": 0..255}"
	AttentionBodyHelp = "body must be {\"slot\": 1..16}"
	FolderHatBodyHelp = `body must be {"folder", "shape", "color"} or {"folder", "auto": true}`
	AgentHatBodyHelp  = `body must be {"shape", "color"} or {"auto": true}`
	HandoffBodyHelp   = `body must be {"account": "<name>"}`
	RestoreBodyHelp   = `body must be {"ids": [...]} up to 16 KB, or none to restore every lost agent`
	RestoreBodyMax    = 16 << 10 // POST /v1/restore refuses a body past this
	StartBodyHelp     = `body must be {"folder" or "project", "tool", "account", "title", "prompt", "machine"} up to 16 KB`
	StartBodyMax      = 16 << 10 // POST /v1/agents refuses a body past this: room for a first prompt of 4000 bytes, escaped
	// PromptBodyHelp is the answer to a prompt whose body doesn't read.
	PromptBodyHelp = `body must be {"text": "...", "mode": "now"|"interrupt"|"queue"|"type"}`
	// ProjectBodyHelp is the answer to a project change whose body doesn't read.
	ProjectBodyHelp = `body must be {"project": "<project id or name>"}, {"project": ""} for none, or {"project": null} for the project of its folder`
	// What POST /v1/stash and POST /v1/magic/view answer a body they can't take.
	StashBodyHelp = "body must be {\"ids\": [...]} or {\"all\": true} ({\"ids\": []} gives them back)"
	StashTooMany  = "at most 16 agents at once"
	MagicBodyHelp = "body must be {\"ids\": [...]}"
	// StashMax is how many agents a take of the magic trick may hold.
	StashMax = 16
)
