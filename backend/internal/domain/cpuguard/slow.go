package cpuguard

import (
	"errors"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Slowing the heaviest agent while the computer is busy (macOS only): every
// process on the agent's terminal goes in background mode (efficiency
// cores, slower disk) until the computer is calm. Only agents whose
// terminal the deck knows: never another program, never the deck's own
// processes, never pid 1 or below. Never a nice value, a stop signal or a
// kill.
const (
	SlowEvery = 30 * time.Second // look again, and slow the processes the agent started since
	SlowCap   = 3                // the guard slows at most this many agents in one busy spell
	SlowFrom  = 5.0              // an agent using less of the CPU (percent of the whole computer) isn't worth slowing
)

// Errors of Slow it and Full speed.
var (
	ErrCantSlow   = errors.New("background mode is macOS only")
	ErrNotBusy    = errors.New("the computer isn't busy")
	ErrNoTerminal = errors.New("the deck doesn't know this agent's terminal (an agent in another app or a background session), or it has ended")
	ErrNotSlowed  = errors.New("this agent isn't slowed")
)

// Who slowed an agent.
const (
	ByGuard = "guard" // the guard's own pick
	ByYou   = "you"   // Slow it
)

// Priority is the slow-down action, the port: a process in background
// mode, or out of it (internal/infrastructure/proc on macOS; a fake in tests).
type Priority interface {
	Background(pid int, on bool) error
}

// Process is one process, as ps lists it (proc.PS).
type Process struct {
	PID, PPID int
	TTY       string  // "ttys012", "pts/3"; "??" or "?" for none
	CPU       float64 // percent of one core, as ps has it
	Start     string  // when it started, to tell a reused pid apart
	Comm      string
}

// Terminal is a deck agent and the terminal it runs on (ttys012, pts/3):
// every process on that terminal counts as the agent's (proc.AgentTerminal).
type Terminal struct {
	TTY   string
	ID    string
	Title string
}

// IsDeck says whether a process is the deck's own: this service (self), a
// helper it runs, or any agentctl (a hook on an agent's terminal too).
func IsDeck(pid, ppid int, comm string, self int) bool {
	return pid == self || ppid == self || ProgramName(comm) == "agentctl"
}

// ProgramName is the name to group a process under: the app it belongs to
// (the first "Name.app" in its path, so an app's helpers count as the app),
// else the program's file name.
func ProgramName(comm string) string {
	if i := strings.Index(comm, ".app/"); i >= 0 {
		comm = comm[:i]
	}
	return strings.TrimPrefix(filepath.Base(comm), "-") // -zsh: a login shell
}

// Slowable says whether the guard may ever touch a process: above pid 1
// and not the deck's own.
func Slowable(p Process, self int) bool {
	return p.PID > 1 && !IsDeck(p.PID, p.PPID, p.Comm, self)
}

// View is one look at the processes.
type View struct {
	Agents map[string]Terminal  // by agent id
	Procs  map[string][]Process // each agent's processes, the deck's left out
	CPU    map[string]float64   // each agent's share of the whole computer
	Alive  map[int]string       // every process: pid to start time
}

// Group sorts every process onto the agents' terminals: each agent's
// processes (only Slowable ones) and its CPU use in percent of the whole
// computer (cores of them), to one decimal.
func Group(agents []Terminal, list []Process, self, cores int) View {
	v := View{Agents: map[string]Terminal{}, Procs: map[string][]Process{}, CPU: map[string]float64{}, Alive: map[int]string{}}
	byTTY := map[string]Terminal{}
	for _, a := range agents {
		byTTY[strings.TrimPrefix(a.TTY, "/dev/")] = a
		v.Agents[a.ID] = a
		v.CPU[a.ID] = 0
	}
	for _, p := range list {
		v.Alive[p.PID] = p.Start
		a, ok := byTTY[p.TTY]
		if !ok || !Slowable(p, self) {
			continue
		}
		v.Procs[a.ID] = append(v.Procs[a.ID], p)
		v.CPU[a.ID] += p.CPU / float64(cores)
	}
	for id, c := range v.CPU {
		v.CPU[id] = math.Round(c*10) / 10
	}
	return v
}

// Pick is the next agent to slow, or "": the heaviest one not taken
// (slowed already, or at Full speed), using at least SlowFrom; the first on
// entering busy (picks 0), then one more each window the computer stays
// busy after the last pick, SlowCap in all. A tie goes to the smaller id.
func Pick(set Setting, now time.Time, picks int, lastPick time.Time, cpu map[string]float64, taken func(id string) bool) string {
	if picks >= SlowCap || (picks > 0 && now.Sub(lastPick) < set.Window()) {
		return ""
	}
	best := ""
	for id, c := range cpu {
		if c < SlowFrom || taken(id) {
			continue
		}
		if best == "" || c > cpu[best] || (c == cpu[best] && id < best) {
			best = id
		}
	}
	return best
}

// Forget drops from recorded (pid to start time) the processes that have
// ended: gone, or the pid now someone else's (another start time).
func Forget(recorded map[int]string, alive map[int]string) {
	for pid, start := range recorded {
		if alive[pid] != start {
			delete(recorded, pid)
		}
	}
}

// Running are the recorded processes that still run (same pid, same start
// time), sorted: a reused pid is never among them.
func Running(recorded map[int]string, alive map[int]string) []int {
	var pids []int
	for pid, start := range recorded {
		if alive[pid] == start {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	return pids
}

// Resume are the processes to take out of background mode when an agent
// goes back to full speed, sorted: the ones recorded for it that still run,
// and every process on its terminal now (one it started while slowed
// inherited background mode).
func Resume(recorded map[int]string, v View, id string) []int {
	pids := map[int]bool{}
	for _, pid := range Running(recorded, v.Alive) {
		pids[pid] = true
	}
	for _, p := range v.Procs[id] {
		pids[p.PID] = true
	}
	out := make([]int, 0, len(pids))
	for pid := range pids {
		out = append(out, pid)
	}
	sort.Ints(out)
	return out
}

// Record is a process the deck put in background mode, as slowed.json keeps
// it.
type Record struct {
	PID   int
	Start string
}

// Recover are the recorded processes to put back to full speed on a start
// after a crash, in the file's order: only those that still run with the
// same start time (a reused pid is left alone), and only Slowable ones.
func Recover(records []Record, list []Process, self int) []int {
	alive := map[int]Process{}
	for _, p := range list {
		alive[p.PID] = p
	}
	var pids []int
	for _, r := range records {
		p, ok := alive[r.PID]
		if !ok || p.Start != r.Start || r.PID <= 1 || IsDeck(p.PID, p.PPID, p.Comm, self) {
			continue
		}
		pids = append(pids, r.PID)
	}
	return pids
}
