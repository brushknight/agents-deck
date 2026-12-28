// Package deckfacts is the port for what a diagnostics report says about
// this deck: versions, counts, board models and states, and the names the
// report must leave out. The management API is its adapter today
// (internal/infrastructure/httpserver/admin).
package deckfacts

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// Source gives the facts and the names.
type Source interface {
	// Names are the words a report leaves out: the user and the host,
	// every agent's title, folder, branch and prompt, every device's name,
	// accounts and Wi-Fi networks.
	Names() []string
	// Facts is the deck as it is now.
	Facts() Facts
}

// Facts is what the report counts and names.
type Facts struct {
	Version   string    // this service's version
	Install   string    // how it was installed
	Platform  string    // GOOS/GOARCH
	GoVersion string    // the Go it was built with
	Started   time.Time // when the service started
	DataDir   string    // the data folder: shown on this computer only
	LogFile   string    // the log: shown on this computer only

	Tools  []string // one per agent: the app it runs in, else its tool
	Boards []Board  // every device in the registry
	Ports  []string // each serial port's state

	Update     Update
	UpdateMode string // notify, auto or off
	ReleaseKey bool   // the release signing key is known
	NetworkOn  bool   // the network listener is on
	Firmware   *Firmware
}

// Board is one device, as the report counts it.
type Board struct {
	State      string // "revoked", "waiting", ...
	Online     bool
	Kind       string // "serial" for a board on a cable or Wi-Fi link
	Model      string
	Type       string
	Firmware   string
	Connection string
}

// Update is the updater's state.
type Update struct {
	State   string
	Version string // the latest version, "" for none
	Error   string // the last check's error, "" for none
}

// Firmware is the firmware catalog in hand.
type Firmware struct {
	Version string
	Boards  int
}

// StatusSource gives what the status line counts (GET /admin/v1/system).
type StatusSource interface {
	Status() Status
}

// Status is the deck as the status line reads it.
type Status struct {
	Version  string    // this service's version
	Platform string    // GOOS/GOARCH
	Install  string    // how it was installed
	Started  time.Time // when the service started
	// ConfigProblem: config.json was broken when the service started ("":
	// it wasn't).
	ConfigProblem string
	// FeedProblem: the shared feed can't be opened after this machine's
	// records went onto it ("": it opened, or never held them).
	FeedProblem string
	// FolderProblem: project folders of this machine the list leaves out
	// (not a full path, or no folder here), naming each project ("":
	// none).
	FolderProblem string

	Boards []StatusBoard // every device in the registry
	Ports  []string      // each serial port's state
	Update Update        // the updater's state and latest version
	// CPU is the CPU guard's state; nil while the guard is off or absent.
	CPU *cpuguard.State
	// TmuxQuiet is how long tmux hasn't answered the deck (0 while it
	// answers).
	TmuxQuiet time.Duration
	// Clocks: this machine's clock against the other machines' (multi-node).
	Clocks ClockFacts
	// Workspace: what can keep the machines from seeing the same state
	// (multi-node).
	Workspace WorkspaceFacts
	// HerdrMachines: the machines saved in herdr that the deck reads
	// ("herdrMachines": true in config.json); nil while that is off.
	HerdrMachines []HerdrMachine
}

// HerdrMachine is how the deck's last read of a herdr machine went.
type HerdrMachine struct {
	Label     string
	Reachable bool   // the last read worked
	Checked   bool   // it was read at least once
	Error     string // the last read's error
}

// ClockFacts is this machine's clock against the other machines', for the
// status line's clockProblem.
type ClockFacts struct {
	// Peers: each machine whose last heartbeat carried a clock.
	Peers []PeerClock
	// Ahead: how far this machine's own HLC readings are ahead of its wall
	// clock (0 while it follows real time). Past clock.MaxAhead, the other
	// machines don't take them in.
	Ahead time.Duration
}

// PeerClock is another machine's wall clock against this one's, from its
// last heartbeat.
type PeerClock struct {
	Machine string
	Skew    time.Duration // how far ahead it is; negative: behind
	RTT     time.Duration // that heartbeat's round trip: the estimate is off by up to half of it
	Skewed  bool          // the skew is worth a warning (clock.Skewed, with its memory of the last measure)
	// Refused: its HLC reading was this far ahead of this machine's wall
	// clock, past clock.MaxAhead, so it wasn't taken in (0: it was).
	Refused time.Duration
}

// StatusBoard is one device, as the status line counts it.
type StatusBoard struct {
	State  string // "revoked", "waiting", ...
	Online bool
	// Offered: a firmware update is offered for it; Firmware is its
	// firmware status ("update", "local", ...; "" when unknown).
	Offered  bool
	Firmware string
}

// WorkspaceFacts is what can keep the machines of a workspace from seeing
// the same state, for the status line's workspaceProblems and agentctl
// doctor. Empty when this machine is in no workspace.
type WorkspaceFacts struct {
	Now     time.Time // when these were read, on this machine's clock
	Version string    // this machine's version
	Port    string    // the port machines reach each other on (deviceAddr's)
	// NoFeedKey: this machine is in a workspace but has no feed key, so
	// nothing it writes to the shared feed is taken in by the others.
	NoFeedKey bool
	// Leaving: this machine left its workspace (or was removed), but
	// machines are still listed here: the leave didn't finish.
	Leaving bool
	Peers   []PeerWorkspace // every machine linked here, by name
	// Members: members of the workspace this machine isn't linked with.
	Members []PendingMember
	// Disputed: names offered with two CAs, whose records the shared feed
	// leaves out until an admin here keeps one.
	Disputed []string
	// View: what this machine's owner should know about being viewed.
	View ViewFacts
}

// ViewFacts is what a machine tells its owner about its view password.
type ViewFacts struct {
	// Reset and ResetBy: the view password was reset without the one
	// before it, less than a day ago (zero: it wasn't), and by whom
	// ("local": a program on this computer, "web": the dashboard).
	Reset   time.Time
	ResetBy string
	// First and FirstBy: a view password was set while none was, less
	// than a day ago: viewing was turned on.
	First   time.Time
	FirstBy string
	// LockedUntil: viewing is locked for every machine until then, after
	// too many wrong passwords from all machines together (zero: it isn't).
	LockedUntil time.Time
	// WrongDay: the wrong view passwords of the last day, from all
	// machines together.
	WrongDay int
	// Unreadable: why the kept count of wrong passwords can't be read ("":
	// it reads). While it can't, every machine is locked out.
	Unreadable string
}

// PeerWorkspace is one machine linked here, as far as the workspace goes.
type PeerWorkspace struct {
	Machine string
	Version string // its version from its last hello ("": not known yet)
	// FeedRefused: since when it refuses this machine's shared feed (zero:
	// it takes it), with its last answer's words; FeedNone when that answer
	// was that it keeps no shared feed at all (an older version).
	FeedRefused    time.Time
	FeedNone       bool
	FeedRefusedWhy string
	// FeedPaused: since when it refuses this machine's batches for its
	// clock readings (zero: it doesn't).
	FeedPaused time.Time
	// HeldBecause: it is cut off here because the machine that introduced
	// it (named) was removed, until an admin here confirms it ("": it
	// isn't). HeldSince: since when.
	HeldBecause string
	HeldSince   time.Time
	// HalfJoined: its join didn't finish (this machine holds no
	// certificate there). Joined: when it was linked here, or its join
	// started.
	HalfJoined bool
	Joined     time.Time
}

// PendingMember is a member of the workspace this machine isn't linked
// with.
type PendingMember struct {
	Machine string
	// State: "joining" (this machine was introduced to it and joins it
	// when it can), "expected" (it was introduced here) or "member"
	// (another member's list has it).
	State string
	By    string    // who introduced it, or whose record names it
	Since time.Time // when that record was written, on the writer's clock (zero: not known)
	Seen  time.Time // when this machine first saw it unlinked, since the service started
	// LastError: why the last try to join it failed, at LastErrorAt ("":
	// none failed here).
	LastError   string
	LastErrorAt time.Time
}
