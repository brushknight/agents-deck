package diagnostics

import (
	"context"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/systemget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// System is the status line the tray app and the Settings page show (GET
// /admin/v1/system). Keep the shape: the tray app reads exactly these keys.
type System struct {
	Version  string    `json:"version"`
	Platform string    `json:"platform"`
	Install  string    `json:"install"`
	Started  time.Time `json:"started"`
	Boards   struct {
		Online  int `json:"online"`
		Total   int `json:"total"`
		Pending int `json:"pending"`
	} `json:"boards"`
	Ports struct {
		New int `json:"new"`
	} `json:"ports"`
	Update struct {
		State   string `json:"state"`
		Version string `json:"version"`
	} `json:"update"`
	FirmwareUpdates int `json:"firmware_updates"`
	// CPU is the CPU guard: how busy the computer is and what is held.
	// Absent while the guard is off.
	CPU *cpuguard.State `json:"cpu,omitempty"`
	// ConfigProblem: config.json was broken when the service started, and
	// it runs closed until the file is fixed and it restarts.
	ConfigProblem string `json:"configProblem,omitempty"`
	// TmuxProblem: tmux, which runs the agents, hasn't answered the deck
	// for TmuxQuietShown or longer ("": it answers).
	TmuxProblem string `json:"tmuxProblem,omitempty"`
	// ClockProblem: another machine's clock is more than clock.WarnSkew
	// from this one's (multi-node; "": none is).
	ClockProblem string `json:"clockProblem,omitempty"`
	// FeedProblem: the shared feed (feed.db) can't be opened, after this
	// machine's projects, links and map went onto it: they can't be
	// changed until it opens ("": it opened).
	FeedProblem string `json:"feedProblem,omitempty"`
	// FolderProblem: some of this machine's project folders can't be used
	// (not a full path, or no folder on this computer), so agents there
	// are in no project; it names each project ("": all can).
	FolderProblem string `json:"folderProblem,omitempty"`
	// WorkspaceProblems: each way the machines of this workspace can be
	// stuck (WorkspaceProblemsOf; absent: none, or no workspace).
	WorkspaceProblems []WorkspaceProblem `json:"workspaceProblems,omitempty"`
	// HerdrMachines: each machine saved in herdr that the deck reads
	// (absent while "herdrMachines" is off), and how its last read went.
	HerdrMachines []HerdrMachine `json:"herdrMachines,omitempty"`
}

// ClockProblemOf words what is wrong with the clocks between machines,
// from your side; "" when nothing is. Neither clock is taken as the right
// one: the fix is the same on both.
//
//   - A machine whose wall clock is too far from this one's (Skewed).
//   - A machine whose clock readings this machine refuses (Refused): they
//     are more than clock.MaxAhead ahead. Its wall clock may well be right
//     by now (a date that was wrong at start and was fixed since), so the
//     skew alone shows nothing.
//   - This machine's own readings ahead of its wall clock by more than
//     clock.MaxAhead (Ahead): the other machines refuse them.
func ClockProblemOf(f deckfacts.ClockFacts) string {
	var off []string
	if f.Ahead > clock.MaxAhead {
		off = append(off, "this machine's clock readings are "+clock.Span(f.Ahead)+
			" ahead of its own clock (its date was wrong at some point): other machines don't take them in until real time catches up, in "+clock.Span(f.Ahead))
	}
	for _, c := range f.Peers {
		switch {
		case c.Refused > 0:
			off = append(off, c.Machine+"'s clock readings are "+clock.Span(c.Refused)+
				" ahead of this machine's clock (its date was wrong at some point): this machine doesn't take them in until real time catches up, in "+clock.Span(c.Refused))
		case c.Skewed:
			off = append(off, c.Machine+"'s clock is "+clock.Words(c.Skew)+": turn on automatic date and time on each machine")
		}
	}
	if len(off) == 0 {
		return ""
	}
	return strings.Join(off, "; ") + ". Until then, changes shared between machines may be put in the wrong order"
}

// TmuxQuietShown is how long tmux has to stay silent before the status line
// says so: a second or two happens when the computer is busy.
const TmuxQuietShown = 30 * time.Second

// TmuxProblemOf words how long tmux hasn't answered, from your side; "" while
// that is shorter than TmuxQuietShown.
func TmuxProblemOf(quiet time.Duration) string {
	if quiet < TmuxQuietShown {
		return ""
	}
	return "tmux not answering for " + cpuguard.Minutes(quiet) +
		": your agents may still be working, but the deck shows the status they last had and types nothing into them until tmux answers again"
}

// What the status line counts, in the words the boards and ports pages
// use: a revoked board, a board waiting for approval, a firmware update
// this build can install (a release, or a build made here), a new port.
const (
	boardRevoked = "revoked"
	boardWaiting = "waiting"
	fwUpdate     = "update"
	fwLocal      = "local"
	portNew      = "new"
)

// RegisterStatus puts the status line's query on b, over src.
func RegisterStatus(b *bus.Bus, src deckfacts.StatusSource) {
	bus.Register(b, func(_ context.Context, _ systemget.SystemGetQuery) (System, error) {
		return StatusOf(src.Status()), nil
	})
}

// StatusOf counts the status line from what the deck is now: every board
// but a revoked one, and of those the ones waiting, online, and with a
// firmware update ready to install.
func StatusOf(st deckfacts.Status) System {
	var s System
	s.Version, s.Platform, s.Install, s.Started = st.Version, st.Platform, st.Install, st.Started.UTC().Truncate(time.Second)
	s.ConfigProblem, s.FeedProblem, s.FolderProblem = st.ConfigProblem, st.FeedProblem, st.FolderProblem
	for _, d := range st.Boards {
		if d.State == boardRevoked {
			continue
		}
		s.Boards.Total++
		if d.State == boardWaiting {
			s.Boards.Pending++
		}
		if d.Online {
			s.Boards.Online++
		}
		if d.Offered && (d.Firmware == fwUpdate || d.Firmware == fwLocal) { // not when this build can't install it
			s.FirmwareUpdates++
		}
	}
	for _, p := range st.Ports {
		if p == portNew {
			s.Ports.New++
		}
	}
	s.Update.State, s.Update.Version = st.Update.State, st.Update.Version
	s.CPU = st.CPU
	s.TmuxProblem = TmuxProblemOf(st.TmuxQuiet)
	s.ClockProblem = ClockProblemOf(st.Clocks)
	s.WorkspaceProblems = WorkspaceProblemsOf(st.Workspace)
	for _, m := range st.HerdrMachines {
		s.HerdrMachines = append(s.HerdrMachines, HerdrMachine(m))
	}
	return s
}

// HerdrMachine is a machine saved in herdr, as the deck last read it:
// reachable once a read through herdr's SSH worked, with the error of the
// last one that didn't ("" before the first read).
type HerdrMachine struct {
	Label     string `json:"label"`
	Reachable bool   `json:"reachable"`
	Checked   bool   `json:"checked"`
	Error     string `json:"error,omitempty"`
}
