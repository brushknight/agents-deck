package main

// agentctl doctor: is this computer ready to run agents? Most useful on a
// server (a Linux machine with no desktop session, such as a second machine
// for multi-node): it checks what the deck needs there and says how to fix
// what's missing, one line each.

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/doctorcheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/hostcheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/machines"
	diagsvc "github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/proc"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// check is one line of the report. A failed check stops agents from
// running; a warning only means something is missing that some agents need.
type check struct {
	name, detail, fix string
	level             int // checkOK, checkWarn, checkFail
}

const (
	checkOK   = int(diagsvc.OK)
	checkWarn = int(diagsvc.Warn)
	checkFail = int(diagsvc.Fail)
)

// doctorEnv is what the checks look at; tests fill it with made-up answers.
type doctorEnv struct {
	goos        string
	shell       string                  // proc.LoginShell
	lookPath    func(string) string     // daemon.LookPathLogin
	run         func(...string) string  // a command's output, "" on failure
	writable    func(dir string) error  // can the data folder be written
	running     func() (string, bool)   // the service's version, and whether it answers
	portFree    func(addr string) bool  // nothing listens on addr now
	machines    func() []machines.State // multi-node: the service's view of the other machines (nil: none)
	tmuxProblem func() string           // the service's tmuxProblem (GET /admin/v1/system); nil: not asked
	login       service.Registration    // what starts the service at login
	linger      func() (on, known bool) // Linux: systemd keeps the user's services after logout
	lingerFix   string                  // how to turn linger on
	cfg         fileConfig
	// separate: AGENTSTERM_HOME points at a data folder of its own (a test
	// instance). The login item is the main deck's, so it is left alone.
	separate bool
	// clockProblem: the service's clockProblem (GET /admin/v1/system), another
	// machine's clock too far from this one's; nil: not asked.
	clockProblem func() string
	// feedProblem: the service's feedProblem (GET /admin/v1/system): its
	// shared feed can't be opened.
	feedProblem func() string
	// folderProblem: the service's folderProblem (GET /admin/v1/system):
	// project folders of this machine it leaves out.
	folderProblem func() string
	// workspaceProblems: how the workspace can be stuck (workspaceProblems
	// in GET /admin/v1/system).
	workspaceProblems func() []hostcheck.Problem
	// herdrMachines: the herdr machines the service reads (herdrMachines
	// in GET /admin/v1/system).
	herdrMachines func() []hostcheck.HerdrMachine
	// removed: who removed this machine and when, as agentctl machines
	// says it (GET /local/machines "removed"); "" when it wasn't.
	removed func() string
}

func doctor(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: agentctl doctor")
	}
	m, _, err := serviceManager()
	if err != nil {
		return err
	}
	env := doctorEnv{
		goos: runtime.GOOS, shell: proc.LoginShell(), lookPath: daemon.LookPathLogin,
		run: func(argv ...string) string {
			out, err := proc.Output(5*time.Second, argv[0], argv[1:]...)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(out))
		},
		writable: writableDir,
		running: func() (string, bool) {
			s, err := quickState()
			if err != nil {
				return "", false
			}
			return s.Server.Version, true
		},
		portFree: func(addr string) bool {
			l, err := net.Listen("tcp", addr)
			if err != nil {
				return false
			}
			l.Close()
			return true
		},
		machines: func() []machines.State {
			var r struct{ Machines []machines.State }
			if callTimeout("GET", "/v1/machines", nil, &r, 3*time.Second) != nil {
				return nil
			}
			return r.Machines
		},
		tmuxProblem: func() string {
			var r struct {
				TmuxProblem string `json:"tmuxProblem"`
			}
			if callTimeout("GET", "/admin/v1/system", nil, &r, 3*time.Second) != nil {
				return ""
			}
			return r.TmuxProblem
		},
		clockProblem: func() string {
			var r struct {
				ClockProblem string `json:"clockProblem"`
			}
			if callTimeout("GET", "/admin/v1/system", nil, &r, 3*time.Second) != nil {
				return ""
			}
			return r.ClockProblem
		},
		feedProblem: func() string {
			var r struct {
				FeedProblem string `json:"feedProblem"`
			}
			if callTimeout("GET", "/admin/v1/system", nil, &r, 3*time.Second) != nil {
				return ""
			}
			return r.FeedProblem
		},
		folderProblem: func() string {
			var r struct {
				FolderProblem string `json:"folderProblem"`
			}
			if callTimeout("GET", "/admin/v1/system", nil, &r, 3*time.Second) != nil {
				return ""
			}
			return r.FolderProblem
		},
		workspaceProblems: func() []hostcheck.Problem {
			var r struct {
				WorkspaceProblems []hostcheck.Problem `json:"workspaceProblems"`
			}
			if callTimeout("GET", "/admin/v1/system", nil, &r, 3*time.Second) != nil {
				return nil
			}
			for i, p := range r.WorkspaceProblems { // they name other machines and their versions
				r.WorkspaceProblems[i] = hostcheck.Problem{Detail: printable(p.Detail), Fix: printable(p.Fix)}
			}
			return r.WorkspaceProblems
		},
		herdrMachines: func() []hostcheck.HerdrMachine {
			var r struct {
				HerdrMachines []diagsvc.HerdrMachine `json:"herdrMachines"`
			}
			if callTimeout("GET", "/admin/v1/system", nil, &r, 3*time.Second) != nil {
				return nil
			}
			var out []hostcheck.HerdrMachine
			for _, x := range r.HerdrMachines {
				out = append(out, hostcheck.HerdrMachine(x))
			}
			return out
		},
		removed: func() string {
			var r machinesReply
			if callTimeout("GET", "/local/machines", nil, &r, 3*time.Second) != nil || r.Removed == nil {
				return ""
			}
			return diagsvc.RemovedLine(r.Removed.By, r.Removed.At, time.Now())
		},
		login: m.Registration(), cfg: loadConfig(), separate: paths.Separate(),
	}
	if sd, ok := m.(*service.Systemd); ok {
		env.linger, env.lingerFix = sd.Linger, sd.LingerHint()
	}
	checks := doctorChecks(env)
	if failed := printChecks(os.Stdout, checks); failed > 0 {
		return fmt.Errorf("%d check(s) failed", failed)
	}
	return nil
}

// doctorChecks asks the doctor's query (services/diagnostics) about the
// computer e describes, on a bus of agentctl's own: the checks run here,
// as this computer, whether or not the service runs.
func doctorChecks(e doctorEnv) []check {
	host := hostcheck.Host{
		OS: e.goos, Shell: e.shell, LookPath: e.lookPath, Run: e.run, DataDir: paths.Data(), Writable: e.writable,
		TmuxSocket: tmux.Socket, Running: e.running, PortFree: e.portFree, Linger: e.linger, LingerFix: e.lingerFix,
		Login: hostcheck.Registration{Kind: e.login.Kind, Registered: e.login.Registered, Where: e.login.Where, Note: e.login.Note},
		Config: hostcheck.Config{LocalAddr: e.cfg.LocalAddr, DeviceAddr: e.cfg.DeviceAddr, Broken: e.cfg.Broken != nil,
			Problem: e.cfg.problem()},
		Separate: e.separate, TestKeys: paths.TestDeckKeys(), AwayWord: node.AwayWord, TmuxProblem: e.tmuxProblem,
		ClockProblem: e.clockProblem, FeedProblem: e.feedProblem, FolderProblem: e.folderProblem,
		WorkspaceProblems: e.workspaceProblems, HerdrMachines: e.herdrMachines, Removed: e.removed,
	}
	if e.machines != nil {
		host.Machines = func() []hostcheck.Machine {
			var out []hostcheck.Machine
			for _, x := range e.machines() {
				out = append(out, hostcheck.Machine{Name: x.Name, Reachable: x.Reachable, OneWay: x.OneWay, RTTMs: x.RTTMs})
			}
			return out
		}
	}
	b := bus.New(nil, nil, nil) // agentctl writes no audit log: the service does
	diagsvc.RegisterDoctor(b, diagsvc.NewDoctor(host))
	got, err := bus.Ask[doctorcheck.DoctorCheckQuery, []diagsvc.Check](context.Background(), b,
		doctorcheck.DoctorCheckQuery{Caller: thisComputer})
	if err != nil {
		return []check{{name: "doctor", level: checkFail, detail: err.Error()}}
	}
	out := make([]check, 0, len(got))
	for _, c := range got {
		out = append(out, check{name: c.Name, detail: c.Detail, fix: c.Fix, level: int(c.Level)})
	}
	return out
}

// thisComputer is agentctl on this computer: what the local socket's caller
// holds.
var thisComputer = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)

// printChecks writes one line per check, a fix under each that has one, and
// returns how many failed.
func printChecks(w io.Writer, checks []check) (failed int) {
	mark := map[int]string{checkOK: "ok  ", checkWarn: "warn", checkFail: "FAIL"}
	for _, c := range checks {
		fmt.Fprintf(w, "%s  %-9s %s\n", mark[c.level], c.name, c.detail)
		if c.fix != "" && c.level != checkOK {
			fmt.Fprintf(w, "                fix: %s\n", c.fix)
		}
		if c.level == checkFail {
			failed++
		}
	}
	return failed
}

// writableDir: dir exists (or can be made) and a file can be written in it.
func writableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".doctor-")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(filepath.Clean(name))
}
