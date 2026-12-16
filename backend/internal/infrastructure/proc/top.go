package proc

import (
	"errors"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/cpumeter"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// TopCommands is how many of an agent's programs CPUUser.Commands lists.
const TopCommands = 3

// TopUsers runs ps once and returns the n biggest users of the CPU. ps's
// %cpu is a decaying average of the last minute or so on macOS, and the
// average over each process's life on Linux. Not on Windows.
func TopUsers(agents []cpuguard.Terminal, n int) cpumeter.Top {
	if runtime.GOOS == "windows" {
		return cpumeter.Top{Why: "not measured on Windows", Users: []cpumeter.User{}}
	}
	all := "-ax"
	if runtime.GOOS == "linux" {
		all = "-e"
	}
	out, err := Output(10*time.Second, "/bin/ps", all, "-o", "pid=,ppid=,tty=,%cpu=,comm=")
	if err != nil {
		return cpumeter.Top{Why: "ps: " + err.Error(), Users: []cpumeter.User{}}
	}
	return cpumeter.Top{Available: true, Users: groupCPU(parsePS(string(out)), agents, os.Getpid(), runtime.NumCPU(), n)}
}

type psRow struct {
	pid, ppid int
	tty       string
	cpu       float64 // percent of one core
	comm      string
	start     string // ps lstart ("Mon Nov 23 10:04:05 2026"), when asked for
}

// parsePS reads `ps -o pid=,ppid=,tty=,%cpu=,comm=`; the program's path is
// last and may hold spaces.
func parsePS(out string) []psRow { return parsePSWith(out, 0) }

// parsePSWith reads ps rows with n more words between %cpu and comm (the
// five of lstart) into start.
func parsePSWith(out string, n int) []psRow {
	var rows []psRow
	for _, l := range strings.Split(out, "\n") {
		f := make([]string, 4+n)
		rest := strings.TrimSpace(l)
		ok := true
		for i := range f {
			var found bool
			f[i], rest, found = strings.Cut(rest, " ")
			rest = strings.TrimLeft(rest, " ")
			ok = ok && found
		}
		pid, e1 := strconv.Atoi(f[0])
		ppid, e2 := strconv.Atoi(f[1])
		cpu, e3 := strconv.ParseFloat(strings.Replace(f[3], ",", ".", 1), 64)
		if !ok || rest == "" || e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		rows = append(rows, psRow{pid, ppid, f[2], cpu, rest, strings.Join(f[4:], " ")})
	}
	return rows
}

// Processes runs ps once for every process, with its start time. Not on
// Windows.
func Processes() ([]cpuguard.Process, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("not on Windows")
	}
	all := "-ax"
	if runtime.GOOS == "linux" {
		all = "-e"
	}
	out, err := Output(10*time.Second, "/bin/ps", all, "-o", "pid=,ppid=,tty=,%cpu=,lstart=,comm=")
	if err != nil {
		return nil, err
	}
	return parseProcesses(string(out)), nil
}

func parseProcesses(out string) []cpuguard.Process {
	var list []cpuguard.Process
	for _, r := range parsePSWith(out, 5) {
		list = append(list, cpuguard.Process{PID: r.pid, PPID: r.ppid, TTY: r.tty, CPU: r.cpu, Start: r.start, Comm: r.comm})
	}
	return list
}

// programName is the name to group a process under: the app it belongs to
// (the first "Name.app" in its path, so an app's helpers count as the app),
// else the program's file name.
func programName(comm string) string { return cpuguard.ProgramName(comm) }

// groupCPU adds up ps rows into the deck (this service, its helpers right
// now, any other agentctl), each agent (every process on its terminal), and
// every other program by name, in percent of the whole machine, and keeps
// the n biggest. The deck is always listed; others only when they use some
// CPU.
func groupCPU(rows []psRow, agents []cpuguard.Terminal, self, cores, n int) []cpumeter.User {
	n = max(n, 1)
	byTTY := map[string]cpuguard.Terminal{}
	for _, a := range agents {
		byTTY[strings.TrimPrefix(a.TTY, "/dev/")] = a
	}
	deck := &cpumeter.User{Kind: "deck", Name: "agents deck"}
	groups := map[string]*cpumeter.User{"deck": deck}
	commands := map[string]map[string]float64{} // by group: each program's share
	for _, r := range rows {
		name := programName(r.comm)
		key, u := "deck", cpumeter.User{}
		a, onAgent := byTTY[r.tty]
		switch {
		case cpuguard.IsDeck(r.pid, r.ppid, r.comm, self):
		case onAgent:
			key, u = "agent "+a.ID, cpumeter.User{Kind: "agent", Name: a.Title, Agent: a.ID}
		default:
			key, u = "program "+name, cpumeter.User{Kind: "program", Name: name}
		}
		g := groups[key]
		if g == nil {
			g = &u
			groups[key] = g
		}
		share := r.cpu / float64(max(cores, 1))
		g.Percent += share
		g.Processes++
		if g.Kind == "agent" {
			if commands[key] == nil {
				commands[key] = map[string]float64{}
			}
			commands[key][name] += share
		}
	}
	var out []cpumeter.User
	for key, g := range groups {
		g.Percent = math.Round(g.Percent*10) / 10
		g.Commands = topCommands(commands[key])
		if g.Percent > 0 || g == deck {
			out = append(out, *g)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Percent != out[j].Percent {
			return out[i].Percent > out[j].Percent
		}
		return out[i].Name < out[j].Name
	})
	for i := range out {
		if i >= n && out[i].Kind == "deck" {
			out[n-1] = out[i]
		}
	}
	return out[:min(n, len(out))]
}

// topCommands is the TopCommands biggest programs, in percent of the whole
// machine; nil when none uses any.
func topCommands(by map[string]float64) []cpumeter.Command {
	var out []cpumeter.Command
	for name, p := range by {
		if p = math.Round(p*10) / 10; p > 0 {
			out = append(out, cpumeter.Command{Name: name, Percent: p})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Percent != out[j].Percent {
			return out[i].Percent > out[j].Percent
		}
		return out[i].Name < out[j].Name
	})
	return out[:min(TopCommands, len(out))]
}
