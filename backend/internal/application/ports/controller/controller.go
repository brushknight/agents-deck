// Package controller holds the ports the transports drive agents through:
// what the live daemon and the demo do for the HTTP API, MCP and the admin
// page. The daemon and the demo implement them; the services in
// application/services and the transports call them.
package controller

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/agentlock"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Controller performs agent actions; the live daemon and demo mode implement it.
type Controller interface {
	Answer(id, promptID, key string) error
	Focus(id string) error
	Interrupt(id string) error
	Dismiss(id string) error
	Resume(id string) error
}

// Locker is a controller that shares its per-agent locks with the bus, so a
// command from the bus and the controller's own work on that agent (a
// prompt, a queued prompt, a restart) take turns. The controller's Answer
// and Interrupt then leave the lock to the bus.
type Locker interface {
	Locks() *agentlock.Locks
}

// Prompter types a task into an agent's session and presses Enter (POST
// /v1/agents/{id}/prompt); with interrupt, it stops the current turn first.
// Queued prompts (services/queue) go in through it too.
type Prompter interface {
	Prompt(id, text string, interrupt bool) error
}

// CleanPrompter types a prompt into an emptied input box, after the queue
// left text there (a crash or a failed send between the paste and Enter):
// it empties lines lines first (daemon.PromptClean). A Prompter without it
// types such a prompt as any other. It takes the agent's lock itself.
type CleanPrompter interface {
	PromptClean(id, text string, lines int) error
}

// HeldPrompter is a Locker whose Prompt and Type take the agent's lock
// themselves. PromptHeld and TypeHeld do the same with the lock already
// held by the caller (the bus, the queue worker), so they don't wait on
// themselves.
type HeldPrompter interface {
	Locker
	PromptHeld(id, text string, interrupt bool) error
	TypeHeld(id, text string) error
}

// CleanHeldPrompter is CleanPrompter with the agent's lock already held by
// the caller (the queue worker): PromptCleanHeld doesn't wait on it. Only a
// CleanHeldPrompter types a prompt clean under the held lock.
type CleanHeldPrompter interface {
	PromptCleanHeld(id, text string, lines int) error
}

// Settler is a Prompter whose agents may not take typing for a few seconds
// after their session starts: Claude Code reports idle before it has drawn
// its input box. Settle waits for that, holding no lock, and the caller
// takes the agent's lock after it; Settling says whether Settle would wait,
// for a caller that can come back later (the queue worker).
type Settler interface {
	Settle(id string)
	Settling(id string) bool
}

// Typer types a prompt into a session even while the agent works ("mode":
// "type"): the tool's own queue takes it, as when you type ahead in its
// chat (Claude Code reads it at its next step). Refused while the agent
// asks a question, so a typed prompt never answers one.
type Typer interface {
	Type(id, text string) error
}

// Hatcher hatches an agent's pet egg that is ready (POST
// /v1/agents/{id}/pet/hatch); it returns an error when the egg isn't ready.
type Hatcher interface {
	Hatch(id string) error
}

// Restorer brings back agents lost with the tmux server (POST /v1/restore):
// the ones listed, or every lost agent when ids is empty.
type Restorer interface {
	RestoreJSON(ids []string) any
}

// Handoffer continues a Claude session in another account (POST
// /v1/agents/{id}/handoff), for when one account runs out of usage.
type Handoffer interface {
	Handoff(id, account string) (string, error)
}

// Watcher lists Claude sessions started by hand in other terminals and puts
// the ones you pick on the deck (GET /v1/live, POST /v1/live/{session}/add).
type Watcher interface {
	LiveJSON() any
	AddLive(sessionID string, slot int) error
}

// LocalController is the local-only extras (unix socket).
type LocalController interface {
	Controller
	Hook(agentID string, body []byte) error
	Create(o CreateOpts) (string, error)
	ResumeSession(sessionID, cwd, title string) (string, error)
	HistoryJSON() any
}

// StatusLiner takes Claude Code's status line reports (agentctl
// statusline): the account's config folder and the status line input.
type StatusLiner interface {
	StatusLine(dir string, body []byte) error
}

// CreateOpts is the body of POST /local/agents.
type CreateOpts struct {
	Dir      string  `json:"dir"`
	Title    string  `json:"title"`
	Tool     string  `json:"tool"`               // claude | codex | gemini | opencode | shell | sim
	Account  string  `json:"account,omitempty"`  // claude: the Claude account to run in ("" = the default)
	Speed    float64 `json:"speed,omitempty"`    // sim only
	Patience int     `json:"patience,omitempty"` // sim only: seconds before auto-answering prompts
}

// Starter starts agents in a folder (the live daemon), for start_agent.
type Starter interface {
	Create(o CreateOpts) (string, error)
	// WaitReady returns once the agent can take a prompt; apperrors.ErrAgentAsking
	// when it asks something first, apperrors.ErrAgentExited when it quit.
	WaitReady(id string, timeout time.Duration) error
}

// Restarter restarts agents on their own conversation, so their connectors
// and tools load again (daemon.Daemon, or the demo's simulated agents). A
// restart always resumes the agent's session; it never starts a new one.
type Restarter interface {
	Restart(id string, force, dry bool) model.RestartResult
	RestartIdle(dry bool) []model.RestartResult
}

// RestartLog is a Restarter that also says how an agent's latest restart
// went, for the management API (daemon.Daemon, or the demo's agents).
type RestartLog interface {
	Restarter
	RestartStatus(id string) model.RestartResult
}

// ProjectBook is the project list as MCP changes it. The admin service
// keeps the list and does every check (admin/projects.go); these tools only
// pass the arguments on. nil: MCP has no project tools.
type ProjectBook interface {
	ListProjects() []ProjectInfo
	CreateProject(p ProjectInfo) (ProjectInfo, error)
	ChangeProject(project string, c ProjectChange) (ProjectInfo, error)
	RemoveProject(project string) error
	// StartInProject starts an agent in one of the project's folders, with
	// its tool and account unless o picks others.
	StartInProject(project string, o ProjectStartOpts) (ProjectStartedAgent, error)
	// FindProject is the project a name (any case), id or alias names.
	FindProject(project string) (ProjectInfo, bool)
}

// ProjectStartOpts picks what start_agent starts in a project; each is
// optional.
type ProjectStartOpts struct {
	Folder, Tool, Account, Title string
}

// ProjectStartedAgent is the agent StartInProject started.
type ProjectStartedAgent struct {
	ID, Project, Folder, Tool string
}

// ProjectInfo is a project as MCP shows it: its folders in full.
type ProjectInfo struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Folders []string `json:"folders"`
	Tool    string   `json:"tool,omitempty"`    // what its agents start with ("" = claude)
	Account string   `json:"account,omitempty"` // the Claude account they start in ("" = the default)
	Agents  int      `json:"agents"`            // agents on the deck working in its folders (list_projects only)
	// Elsewhere is its folders on the other machines of the workspace, as
	// written there; Folders are this machine's.
	Elsewhere []MachineFolder `json:"elsewhere,omitempty"`
	// Tags are its tags (`ios`, `web`): where its new agents start can
	// follow them (placement).
	Tags []string `json:"tags,omitempty"`
}

// MachineFolder is a project folder on another machine of the workspace.
type MachineFolder struct {
	Machine string `json:"machine"`
	Folder  string `json:"folder"`
}

// ProjectChange is what update_project changes; nil and empty leave a part
// as it is.
type ProjectChange struct {
	Name, Tool, Account       *string
	AddFolders, RemoveFolders []string
}

// AgentIDEnv is in the environment of every agent the deck starts, restarts
// or resumes: its deck id. agentctl mcp sends it with each call (AgentHeader).
const AgentIDEnv = "AGENTSDECK_AGENT_ID"

// Mover moves a Claude agent's conversation between the machines of a
// workspace (multi-node, domain/move): the machine it leaves describes
// and stops it, the machine it moves to resumes it (daemon.Daemon).
type Mover interface {
	// Leaving describes agent id for a move, changing nothing: only a
	// Claude agent the deck started, with a session and a transcript.
	Leaving(id string) (Leaving, error)
	// StopForMove stops agent id's Claude and waits for it to finish
	// writing; the agent stays on the deck, ended and resumable, marked as
	// moving to machine to (never taken off the board meanwhile), until
	// the move is done (then Dismiss) or for good if it fails.
	StopForMove(id, to string) error
	// MoveEnded clears agent id's moving mark as its export ends; a move
	// that didn't hand it over (handed false) leaves it on the board,
	// ended and resumable under the same id, for an ended agent's whole
	// time from now.
	MoveEnded(id string, handed bool)
	// ArriveIn is the projects folder of the Claude account a moved
	// conversation goes in (account by name; "" the default) and the
	// account's name.
	ArriveIn(account string) (dir, name string, err error)
	// Arrive resumes a moved conversation here as a new agent.
	Arrive(a Arriving) (string, error)
	// Dismiss takes agent id off this deck (a move is done).
	Dismiss(id string) error
	// StillEnded: agent id is here, ended, with no Claude running (not
	// resumed or restarted since it was stopped for a move). When it
	// isn't, why says what happened to it, as words for the audit log.
	StillEnded(id string) (ok bool, why string)
	// HasSession: an agent of this deck, in any state, holds session.
	HasSession(session string) bool
	// Busy: an agent of this deck that isn't ended works in folder's
	// repository (folder itself, a folder above or below it, another
	// worktree of the same repository).
	Busy(folder string) bool
	// FolderKey is folder's repository (its git common folder), or the
	// folder itself, resolved, outside one: handovers into folders with one
	// key run one at a time.
	FolderKey(folder string) string
	// Land holds folder's repository (FolderKey) for a handover landing
	// in it: no agent starts there, by any path, until release; ok false
	// while another handover holds it.
	Land(folder string) (release func(), ok bool)
}

// Leaving is an agent as it leaves this machine.
type Leaving struct {
	SessionID, Transcript, ProjectsDir string
	Cwd, Title, AITitle, LastPrompt    string
}

// Arriving is a moved conversation to resume here.
type Arriving struct {
	SessionID, Transcript, Account  string
	Cwd, Title, AITitle, LastPrompt string
}
