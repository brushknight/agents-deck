package diagnostics

import (
	"context"
	"fmt"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/doctorcheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/hostcheck"
)

// Level is how a check went. A failed check stops agents from running; a
// warning only means something is missing that some agents need.
type Level int

const (
	OK Level = iota
	Warn
	Fail
)

// Check is one line of agentctl doctor's report, and how to fix it.
type Check struct {
	Name, Detail, Fix string
	Level             Level
}

// Doctor answers agentctl doctor: is this computer ready to run agents?
// It reads the computer through host and nothing else.
type Doctor struct {
	host hostcheck.Host
}

// NewDoctor checks host.
func NewDoctor(host hostcheck.Host) *Doctor { return &Doctor{host: host} }

// RegisterDoctor puts the doctor's checks on b.
func RegisterDoctor(b *bus.Bus, d *Doctor) {
	bus.Register(b, d.Checks)
}

// Checks runs every check, in the order the report prints them.
func (d *Doctor) Checks(_ context.Context, _ doctorcheck.DoctorCheckQuery) ([]Check, error) {
	e := d.host
	var out []Check
	add := func(c Check) { out = append(out, c) }

	// The shell agents start in.
	if e.Shell != "" && e.Shell != "sh" {
		add(Check{Name: "shell", Detail: e.Shell + " (agents start in it as a login shell)"})
	} else {
		add(Check{Name: "shell", Level: Fail, Detail: "no login shell found",
			Fix: "set your account's login shell (chsh), or $SHELL"})
	}

	// tmux runs every agent.
	if p := e.LookPath("tmux"); p != "" {
		v := e.Run(p, "-V")
		add(Check{Name: "tmux", Detail: strings.TrimSpace(v+" · server "+e.TmuxSocket) + " (" + p + ")"})
	} else {
		add(Check{Name: "tmux", Level: Fail, Detail: "not found on your login PATH",
			Fix: "install tmux (brew install tmux, apt install tmux, or environment.systemPackages on NixOS)"})
	}

	// The tools agents run, and git for moving work between machines.
	for _, t := range []struct{ name, what, install string }{
		{"claude", "Claude Code", "npm install -g @anthropic-ai/claude-code, then sign in: claude"},
		{"codex", "Codex", "npm install -g @openai/codex, then sign in: codex"},
		{"git", "git", "install git"},
	} {
		if p := e.LookPath(t.name); p != "" {
			add(Check{Name: t.name, Detail: p})
		} else {
			add(Check{Name: t.name, Level: Warn, Detail: t.what + " isn't on your login PATH", Fix: t.install})
		}
	}

	// The data folder.
	if err := e.Writable(e.DataDir); err != nil {
		add(Check{Name: "data", Level: Fail, Detail: e.DataDir + ": " + err.Error(),
			Fix: "make it writable for your user, or set AGENTSTERM_HOME to a folder that is"})
	} else {
		add(Check{Name: "data", Detail: e.DataDir})
	}

	// The service, now and at login.
	if v, ok := e.Running(); ok {
		add(Check{Name: "service", Detail: "running, version " + v})
		// tmux stopped answering the service: agents look frozen.
		if e.TmuxProblem != nil {
			if p := e.TmuxProblem(); p != "" {
				add(Check{Name: "tmux", Level: Warn, Detail: p,
					Fix: "it often comes back by itself; if not, see whether tmux answers you: tmux -L " + e.TmuxSocket + " ls, and look at the service log"})
			}
		}
	} else if e.Separate {
		add(Check{Name: "service", Level: Fail, Detail: "not running", Fix: "agentctl serve (with this AGENTSTERM_HOME)"})
	} else {
		add(Check{Name: "service", Level: Fail, Detail: "not running", Fix: "agentctl install (or agentctl serve in a terminal)"})
	}
	switch {
	case e.Separate:
		add(Check{Name: "at login", Detail: "not checked: AGENTSTERM_HOME is a data folder of its own, and the login item belongs to the main deck"})
		add(Check{Name: "other apps", Detail: "test deck: not watching other apps (Orca, cmux, herdr, Codex, Claude sessions started elsewhere), so it never reaches a real session"})
		if e.TestKeys != "" {
			add(Check{Name: "keys", Level: Warn, Detail: "files in " + e.TestKeys + " (test deck): the CA's key, the Wi-Fi password and bot tokens are in plain 0600 files, not the Keychain",
				Fix: "fine for a deck a test made; a real deck never keeps them there"})
		}
	case !e.Login.Registered:
		add(Check{Name: "at login", Level: Warn, Detail: "not set up to start at login", Fix: "agentctl install"})
	case e.Login.Note != "":
		add(Check{Name: "at login", Level: Warn, Detail: e.Login.Kind + ": " + e.Login.Note, Fix: "agentctl install"})
	default:
		add(Check{Name: "at login", Detail: e.Login.Kind + " (" + e.Login.Where + ")"})
	}

	// Linux: without linger the service and its agents stop at logout.
	if e.OS == "linux" && e.Linger != nil {
		switch on, known := e.Linger(); {
		case !known:
			add(Check{Name: "linger", Level: Warn, Detail: "couldn't ask loginctl", Fix: e.LingerFix})
		case on:
			add(Check{Name: "linger", Detail: "on: the service keeps running after you log out"})
		default:
			add(Check{Name: "linger", Level: Warn, Detail: "off", Fix: e.LingerFix})
		}
	}

	// The ports: the service's own while it runs, else they must be free.
	_, up := e.Running()
	for _, p := range []struct{ name, addr string }{{"dashboard", e.Config.LocalAddr}, {"devices", e.Config.DeviceAddr}} {
		switch {
		case p.addr == "":
		case up:
			add(Check{Name: "port", Detail: p.addr + " (" + p.name + "): the service's"})
		case e.PortFree(p.addr):
			add(Check{Name: "port", Detail: p.addr + " (" + p.name + "): free"})
		default:
			add(Check{Name: "port", Level: Fail, Detail: p.addr + " (" + p.name + "): another program listens on it",
				Fix: "stop that program, or give this deck other ports (localAddr, deviceAddr in config.json)"})
		}
	}

	// Multi-node: each link, and which way it fails.
	if up && e.Machines != nil {
		for _, x := range e.Machines() {
			switch {
			case x.Reachable:
				add(Check{Name: "machine", Detail: fmt.Sprintf("%s: online · %d ms", x.Name, x.RTTMs)})
			case x.OneWay:
				add(Check{Name: "machine", Level: Warn, Detail: x.Name + " reaches this machine, this machine can't reach it",
					Fix: "open port 7341 on " + x.Name + " (its firewall), or check the address in agentctl machines"})
			default:
				add(Check{Name: "machine", Level: Warn, Detail: x.Name + ": " + e.AwayWord + ", both ways",
					Fix: "is " + x.Name + " on, with agentctl running and port 7341 open?"})
			}
		}
	}

	// Multi-node: clocks too far apart put shared changes in the wrong order.
	if up && e.ClockProblem != nil {
		if p := e.ClockProblem(); p != "" {
			add(Check{Name: "clock", Level: Warn, Detail: p,
				Fix: "keep automatic date and time on, on each machine (macOS: System Settings, General, Date & Time; Linux: timedatectl set-ntp true); readings ahead catch up by themselves"})
		}
	}

	// The shared feed: once the records are on it, the deck doesn't fall
	// back to the old files.
	if up && e.FeedProblem != nil {
		if p := e.FeedProblem(); p != "" {
			add(Check{Name: "shared feed", Level: Warn, Detail: p,
				Fix: "restart agentctl; if it stays, move feed.db aside in the data folder (this machine's records come back from the other machines of its workspace)"})
		}
	}

	// Multi-node: each way the workspace can be stuck, with its fix.
	if up && e.WorkspaceProblems != nil {
		for _, p := range e.WorkspaceProblems() {
			add(Check{Name: "workspace", Level: Warn, Detail: p.Detail, Fix: p.Fix})
		}
	}

	// herdr machines: each one the service reads through herdr's SSH.
	if up && e.HerdrMachines != nil {
		for _, m := range e.HerdrMachines() {
			switch {
			case m.Reachable:
				add(Check{Name: "herdr machine", Detail: m.Label + ": reachable through herdr"})
			case !m.Checked:
				add(Check{Name: "herdr machine", Detail: m.Label + ": not read yet"})
			default:
				add(Check{Name: "herdr machine", Level: Warn, Detail: m.Label + ": " + m.Error,
					Fix: "check it with: herdr machine status \"" + m.Label + "\"; to sign in again: herdr machine reconnect \"" + m.Label + "\" (in a terminal)"})
			}
		}
	}

	// Removed by another machine: said once, as a fact (nothing to fix
	// unless it wants back in), until it joins again or leaves.
	if up && e.Removed != nil {
		if p := e.Removed(); p != "" {
			add(Check{Name: "workspace", Level: OK, Detail: p + "; " + RemovedHint})
		}
	}

	// Project folders the list leaves out: agents there are in no project.
	if up && e.FolderProblem != nil {
		if p := e.FolderProblem(); p != "" {
			add(Check{Name: "project folders", Level: Warn, Detail: p,
				Fix: "on the dashboard, open Projects and give each of those projects its folder again, as a full path"})
		}
	}

	// config.json: the problem line, as status and the dashboard say it.
	if p := e.Config.Problem; p != "" {
		add(Check{Name: "config", Level: Warn, Detail: p})
	}

	// The network listener boards, phones and other machines connect to.
	if e.Config.Broken {
		add(Check{Name: "network", Detail: "off (config.json is broken): only this computer can reach the deck"})
	} else if e.Config.DeviceAddr == "" {
		add(Check{Name: "network", Detail: "off (deviceAddr is empty): only this computer can reach the deck"})
	} else {
		add(Check{Name: "network", Detail: "listening on " + e.Config.DeviceAddr + " for paired devices (TLS 1.3); other machines and boards need it open in the firewall"})
	}
	return out, nil
}
