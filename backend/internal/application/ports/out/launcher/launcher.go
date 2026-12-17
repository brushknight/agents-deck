// Package launcher is the port for starting and stopping agents on the
// deck's own terminal server (tmux): what start, restart, restore and
// resume ask of it beyond typing into a terminal (that is the terminal
// port), how each tool is started there, and Claude's accounts.
//
// The adapters are in the daemon: the tmux server, the login shell and
// Claude's accounts.
package launcher

// Server is the deck's own terminal server. Sessions are named by their
// tmux session name (the agent record's TmuxName).
type Server interface {
	// Start runs argv in a new session called name, in folder dir, with
	// env added to its environment.
	Start(name, dir string, env, argv []string) error
	// Has says whether a session called name runs now.
	Has(name string) bool
	// PanePID is the process the session runs; 0 when there is none.
	PanePID(name string) int
	// Send types literal into the session, then presses keys by name.
	Send(name, literal string, keys ...string) error
	// Kill stops the session.
	Kill(name string) error
	// Alive says whether process pid still runs.
	Alive(pid int) bool
	// List names every session that runs now, and says whether the server
	// itself runs. err: the listing failed (timed out, errored), so nothing
	// is known; a server that isn't running is not an error (running false,
	// no sessions).
	List() (live map[string]bool, running bool, err error)
}

// Account is a Claude account: a name and the folder Claude keeps its
// settings and transcripts in.
type Account struct {
	Name  string
	Dir   string // as written in config.json ("~/" allowed)
	Color string // a hat colour
}

// Commands are how each tool starts on the server.
type Commands interface {
	// Claude runs Claude Code with the deck's hooks in account acc, with
	// session (--session-id or --resume and the id). title is Claude's
	// session name, only when the user chose it ("" leaves Claude's own).
	Claude(title string, acc Account, session []string) []string
	// Login runs inner in the user's login shell, so the agent gets their
	// normal PATH and environment.
	Login(inner []string) []string
	// Shell is the user's login shell, for a shell agent.
	Shell() string
	// Env is the environment of agent id: its id and the deck's socket.
	Env(id string) []string
	// AccountOf is the Claude account an agent runs in: the one it was
	// started in (account, by name), else the one its transcript is in,
	// else Claude Code's default folder.
	AccountOf(account, transcript string) Account
	// SimTranscript is where simulated agent id writes its transcript.
	SimTranscript(id string) string
}

// Accounts are the Claude accounts set up on this computer.
type Accounts interface {
	// Find is the account called name.
	Find(name string) (Account, bool)
	// Default is the account new agents start in.
	Default() Account
	// InUse says whether more than one account is set up.
	InUse() bool
	// Same says whether a and b are one folder.
	Same(a, b Account) bool
	// CopySession copies a session's transcript from one account's folder
	// into the other's, and answers where the copy is.
	CopySession(transcript string, from, to Account) (string, error)
}
