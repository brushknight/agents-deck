package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/doctorcheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/hostcheck"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// A made-up Linux server, every answer a fake: nothing here looks at the
// computer the test runs on.
func host() hostcheck.Host {
	tools := map[string]string{"tmux": "/opt/made-up/bin/tmux", "claude": "/opt/made-up/bin/claude", "git": "/opt/made-up/bin/git"}
	return hostcheck.Host{
		OS: "linux", Shell: "/opt/made-up/bin/bash",
		LookPath:   func(n string) string { return tools[n] },
		Run:        func(argv ...string) string { return "tmux 3.5a" },
		DataDir:    "/srv/made-up/agents-terminal",
		Writable:   func(string) error { return nil },
		TmuxSocket: "agentsdeck-made-up",
		Running:    func() (string, bool) { return "0.8.0", true },
		PortFree:   func(string) bool { return true },
		Login:      hostcheck.Registration{Kind: "systemd", Registered: true, Where: "/srv/made-up/agents-deck.service"},
		Linger:     func() (bool, bool) { return false, true },
		LingerFix:  "loginctl enable-linger demo",
		Config:     hostcheck.Config{LocalAddr: "127.0.0.1:7340", DeviceAddr: ":7341"},
		AwayWord:   "out of reach",
	}
}

func lines(cs []Check) string {
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "%d %s: %s", c.Level, c.Name, c.Detail)
		if c.Fix != "" {
			fmt.Fprintf(&b, " / fix: %s", c.Fix)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func check(t *testing.T, h hostcheck.Host) string {
	t.Helper()
	cs, err := NewDoctor(h).Checks(context.Background(), doctorcheck.DoctorCheckQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return lines(cs)
}

func TestDoctorEveryCheck(t *testing.T) {
	h := host()
	h.Machines = func() []hostcheck.Machine {
		return []hostcheck.Machine{{Name: "attic", Reachable: true, RTTMs: 38}, {Name: "garage", OneWay: true}, {Name: "shed"}}
	}
	h.Config.Problem = "config.json is broken (made up)"
	want := `0 shell: /opt/made-up/bin/bash (agents start in it as a login shell)
0 tmux: tmux 3.5a · server agentsdeck-made-up (/opt/made-up/bin/tmux)
0 claude: /opt/made-up/bin/claude
1 codex: Codex isn't on your login PATH / fix: npm install -g @openai/codex, then sign in: codex
0 git: /opt/made-up/bin/git
0 data: /srv/made-up/agents-terminal
0 service: running, version 0.8.0
0 at login: systemd (/srv/made-up/agents-deck.service)
1 linger: off / fix: loginctl enable-linger demo
0 port: 127.0.0.1:7340 (dashboard): the service's
0 port: :7341 (devices): the service's
0 machine: attic: online · 38 ms
1 machine: garage reaches this machine, this machine can't reach it / fix: open port 7341 on garage (its firewall), or check the address in agentctl machines
1 machine: shed: out of reach, both ways / fix: is shed on, with agentctl running and port 7341 open?
1 config: config.json is broken (made up)
0 network: listening on :7341 for paired devices (TLS 1.3); other machines and boards need it open in the firewall
`
	if got := check(t, h); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// The service is asked twice, as before: once for its own line, once for
// the ports (so a service that stops in between shows as stopped, then its
// ports as free or taken).
func TestDoctorAsksTheServiceTwice(t *testing.T) {
	h := host()
	n := 0
	h.Running = func() (string, bool) { n++; return "0.8.0", n == 1 }
	got := check(t, h)
	if n != 2 || !strings.Contains(got, "0 service: running, version 0.8.0\n") || !strings.Contains(got, "0 port: :7341 (devices): free\n") {
		t.Errorf("%d asks:\n%s", n, got)
	}
}

func TestDoctorFailures(t *testing.T) {
	h := host()
	h.Shell = "sh"
	h.LookPath = func(string) string { return "" }
	h.Writable = func(string) error { return errors.New("read-only") }
	h.Running = func() (string, bool) { return "", false }
	h.PortFree = func(a string) bool { return a != ":7341" }
	h.Login = hostcheck.Registration{Kind: "systemd", Registered: true, Note: "registered for another agentctl"}
	h.Linger = func() (bool, bool) { return false, false }
	h.Machines = func() []hostcheck.Machine { t.Error("machines asked while the service is down"); return nil }
	h.Config = hostcheck.Config{LocalAddr: "127.0.0.1:7340", DeviceAddr: ":7341", Broken: true}
	want := `2 shell: no login shell found / fix: set your account's login shell (chsh), or $SHELL
2 tmux: not found on your login PATH / fix: install tmux (brew install tmux, apt install tmux, or environment.systemPackages on NixOS)
1 claude: Claude Code isn't on your login PATH / fix: npm install -g @anthropic-ai/claude-code, then sign in: claude
1 codex: Codex isn't on your login PATH / fix: npm install -g @openai/codex, then sign in: codex
1 git: git isn't on your login PATH / fix: install git
2 data: /srv/made-up/agents-terminal: read-only / fix: make it writable for your user, or set AGENTSTERM_HOME to a folder that is
2 service: not running / fix: agentctl install (or agentctl serve in a terminal)
1 at login: systemd: registered for another agentctl / fix: agentctl install
1 linger: couldn't ask loginctl / fix: loginctl enable-linger demo
0 port: 127.0.0.1:7340 (dashboard): free
2 port: :7341 (devices): another program listens on it / fix: stop that program, or give this deck other ports (localAddr, deviceAddr in config.json)
0 network: off (config.json is broken): only this computer can reach the deck
`
	if got := check(t, h); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestDoctorOtherCases(t *testing.T) {
	h := host()
	h.Separate = true
	h.Running = func() (string, bool) { return "", false }
	h.Config.DeviceAddr = ""
	h.Linger = func() (bool, bool) { return true, true }
	got := check(t, h)
	for _, w := range []string{
		"2 service: not running / fix: agentctl serve (with this AGENTSTERM_HOME)\n",
		"0 at login: not checked: AGENTSTERM_HOME is a data folder of its own",
		"0 other apps: test deck: not watching other apps",
		"0 linger: on: the service keeps running after you log out\n",
		"0 network: off (deviceAddr is empty): only this computer can reach the deck\n",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("lacks %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, "agentctl install") || strings.Contains(got, "(devices)") {
		t.Errorf("%s", got)
	}
	if strings.Contains(got, "keys:") {
		t.Errorf("a separate deck without test keys has a keys line:\n%s", got)
	}
	h.TestKeys = "/e2e/d1/data/keys"
	if got := check(t, h); !strings.Contains(got, "1 keys: files in /e2e/d1/data/keys (test deck)") {
		t.Errorf("a test deck's key files aren't named:\n%s", got)
	}

	h = host()
	h.Login = hostcheck.Registration{}
	h.OS = "darwin"
	if got := check(t, h); !strings.Contains(got, "1 at login: not set up to start at login / fix: agentctl install\n") || strings.Contains(got, "linger") {
		t.Errorf("%s", got)
	}
}

// The doctor's query works on this computer only, needs admin, and a
// refusal is audited once.
func TestDoctorQueryIsLocal(t *testing.T) {
	a := &recAudit{}
	b := bus.New(nil, a, nil)
	RegisterDoctor(b, NewDoctor(host()))
	ctx := context.Background()
	if _, err := bus.Ask[doctorcheck.DoctorCheckQuery, []Check](ctx, b, doctorcheck.DoctorCheckQuery{Caller: network("desk-panel", access.Admin).c}); !errors.Is(err, apperrors.ErrLocalOnly) {
		t.Errorf("from the network: %v", err)
	}
	if _, err := bus.Ask[doctorcheck.DoctorCheckQuery, []Check](ctx, b, doctorcheck.DoctorCheckQuery{Caller: here(access.Act).c}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("with act: %v", err)
	}
	cs, err := bus.Ask[doctorcheck.DoctorCheckQuery, []Check](ctx, b, doctorcheck.DoctorCheckQuery{Caller: here(access.Admin).c})
	if err != nil || len(cs) == 0 {
		t.Errorf("this computer: %d checks, %v", len(cs), err)
	}
	if len(a.lines) != 2 || a.lines[0] != "desk-panel agentctl doctor" || a.lines[1] != "local agentctl doctor" {
		t.Errorf("audit: %q", a.lines)
	}
}

// The service, its ports and its queries read nothing themselves: no
// files, no network, no processes. The adapters do.
func TestReadsOnlyThroughPorts(t *testing.T) {
	banned := []string{"os", "io/fs", "io/ioutil", "path/filepath", "net", "syscall", "os/exec", "os/user", "runtime"}
	dirs := []string{".", "../../ports/in/queries/diagnosticsget", "../../ports/in/queries/logtail",
		"../../ports/in/queries/doctorcheck", "../../ports/out/deckfacts", "../../ports/out/logfile",
		"../../ports/out/hostcheck", "../../../domain/diagnostics"}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		if len(files) == 0 {
			t.Errorf("%s: no files", dir)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			pf, err := parser.ParseFile(token.NewFileSet(), f, src, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, im := range pf.Imports {
				p, _ := strconv.Unquote(im.Path.Value)
				for _, b := range banned {
					if p == b || strings.HasPrefix(p, b+"/") {
						t.Errorf("%s imports %s", f, p)
					}
				}
			}
		}
	}
}

// tmux not answering the running service shows as a warning; a service
// that doesn't run isn't asked.
func TestDoctorTmuxNotAnswering(t *testing.T) {
	h := host()
	asked := 0
	h.TmuxProblem = func() string { asked++; return TmuxProblemOf(3 * time.Minute) }
	got := check(t, h)
	want := "1 tmux: tmux not answering for 3 minutes: your agents may still be working, but the deck shows the status they last had and types nothing into them until tmux answers again / fix: it often comes back by itself; if not, see whether tmux answers you: tmux -L agentsdeck-made-up ls, and look at the service log\n"
	if !strings.Contains(got, want) {
		t.Errorf("got:\n%s\nwant a line:\n%s", got, want)
	}
	h.TmuxProblem = func() string { asked++; return "" }
	if got := check(t, h); strings.Count(got, " tmux: ") != 1 {
		t.Errorf("tmux answers, yet:\n%s", got)
	}
	h.Running = func() (string, bool) { return "", false }
	asked = 0
	check(t, h)
	if asked != 0 {
		t.Errorf("asked a service that doesn't run %d times", asked)
	}
}

func TestDoctorClockSkew(t *testing.T) {
	h := host()
	problem := ClockProblemOf(deckfacts.ClockFacts{Peers: []deckfacts.PeerClock{
		{Machine: "attic", Skew: 2 * time.Minute, RTT: 40 * time.Millisecond, Skewed: true},
		{Machine: "loft", Skew: -5 * time.Second}, // close enough: not named
	}})
	h.ClockProblem = func() string { return problem }
	got := check(t, h)
	want := "1 clock: attic's clock is 2 minutes ahead of this machine's: turn on automatic date and time on each machine. Until then, changes shared between machines may be put in the wrong order / fix: keep automatic date and time on, on each machine (macOS: System Settings, General, Date & Time; Linux: timedatectl set-ntp true); readings ahead catch up by themselves\n"
	if !strings.Contains(got, want) {
		t.Errorf("got:\n%s\nwant a line:\n%s", got, want)
	}
	h.ClockProblem = func() string { return "" }
	if got := check(t, h); strings.Contains(got, " clock: ") {
		t.Errorf("clocks agree, yet:\n%s", got)
	}
}

func TestDoctorFeedProblem(t *testing.T) {
	h := host()
	h.FeedProblem = func() string { return "the shared feed (feed.db) can't be opened: made-up error" }
	if got := check(t, h); !strings.Contains(got, "shared feed: the shared feed (feed.db) can't be opened: made-up error / fix: restart agentctl") {
		t.Errorf("got:\n%s", got)
	}
	h.FeedProblem = func() string { return "" }
	if got := check(t, h); strings.Contains(got, "shared feed:") {
		t.Errorf("the feed opened, yet:\n%s", got)
	}
}

func TestDoctorFolderProblem(t *testing.T) {
	h := host()
	h.FolderProblem = func() string {
		return "project folders left out of the project list, so agents there are in no project: shop: ~/dev/shop isn't a full path"
	}
	if got := check(t, h); !strings.Contains(got, "project folders: project folders left out of the project list, so agents there are in no project: shop: ~/dev/shop isn't a full path / fix: on the dashboard") {
		t.Errorf("got:\n%s", got)
	}
	h.FolderProblem = func() string { return "" }
	if got := check(t, h); strings.Contains(got, "project folders:") {
		t.Errorf("every folder can be used, yet:\n%s", got)
	}
}

// One line per herdr machine the service reads: reachable, not read yet,
// or the last error with how to check it.
func TestDoctorHerdrMachines(t *testing.T) {
	h := host()
	h.HerdrMachines = func() []hostcheck.HerdrMachine {
		return []hostcheck.HerdrMachine{
			{Label: "Build machine", Reachable: true, Checked: true},
			{Label: "Lab box", Checked: true, Error: "herdr --machine p2 api: ssh: connect to host 192.0.2.9 port 22: Connection refused"},
			{Label: "New box"},
		}
	}
	got := check(t, h)
	for _, want := range []string{
		"herdr machine: Build machine: reachable through herdr",
		"herdr machine: Lab box: herdr --machine p2 api: ssh: connect to host 192.0.2.9 port 22: Connection refused / fix: check it with: herdr machine status \"Lab box\"",
		"herdr machine: New box: not read yet",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	h.HerdrMachines = func() []hostcheck.HerdrMachine { return nil }
	if got := check(t, h); strings.Contains(got, "herdr machine:") {
		t.Errorf("herdr machines off, yet:\n%s", got)
	}
}
