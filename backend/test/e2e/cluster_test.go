//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// A Scenario is one story the decks act out. Each lives in a file of its
// own (scenario_*.go) and adds itself in an init with Add; TestScenarios
// runs them all, side by side, each with decks of its own.
type Scenario struct {
	Name string
	// Needs names what the binary must do for the scenario to mean
	// something (see Feature); without it, the scenario is skipped and says
	// why. A later PR that adds the feature makes it run.
	Needs []Feature
	Run   func(t *testing.T)
}

var scenarios []Scenario

// Add registers a scenario (from an init).
func Add(s Scenario) { scenarios = append(scenarios, s) }

// Feature is something a build may or may not do yet.
type Feature string

const (
	// Tmux: a real tmux is installed, so the decks run real shell agents.
	Tmux Feature = "tmux"
	// Members: a machine introduces the others to a new one (GET
	// /local/machines has "members").
	Members Feature = "members"
	// Feed: the shared feed (feed.db), with projects and the map on it.
	Feed Feature = "feed"
	// RemoteStart: agentctl new --on <machine> starts an agent there.
	RemoteStart Feature = "remote-start"
	// Before: a binary of an earlier build was given (-before), to run on a
	// data folder first.
	Before Feature = "before"
	// NoFeed: a binary of a build without the shared feed was given
	// (-nofeed), for a machine that gains the feed later.
	NoFeed Feature = "nofeed"
	// ClockOffset: a deck can run with its clock off by a set amount. No
	// build can yet: the scenario waits for a test hook in the clock.
	ClockOffset Feature = "clock-offset"
)

var (
	featOnce sync.Once
	feats    map[Feature]bool
)

// has says whether the binary does f, found out once per run with a deck
// of its own.
func has(t *testing.T, f Feature) bool {
	featOnce.Do(func() { feats = probe(t) })
	return feats[f]
}

func probe(t *testing.T) map[Feature]bool {
	out := map[Feature]bool{Tmux: run.tmux != "", Before: *flagBefore != "", NoFeed: *flagNoFeed != ""}
	d := NewDeck(t, "probe", nil)
	d.Start()
	var m map[string]json.RawMessage
	d.API("GET", "/local/machines", nil, &m)
	_, out[Members] = m["members"]
	_, err := os.Stat(filepath.Join(d.Dir, "feed.db"))
	out[Feed] = err == nil
	help, _ := d.CLI("help")
	out[RemoteStart] = strings.Contains(help, "agentctl new <dir> --on <machine>")
	d.Stop()
	var have []string
	for f, ok := range out {
		if ok {
			have = append(have, string(f))
		}
	}
	sort.Strings(have)
	t.Logf("this build does: %s", strings.Join(have, ", "))
	return out
}

func TestScenarios(t *testing.T) {
	has(t, Tmux) // probe before the scenarios go parallel
	// E2E_REQUIRE (comma-separated features) turns a skip into a failure:
	// CI names what the branch must do, so a scenario can't pass by
	// skipping.
	for _, f := range strings.Split(os.Getenv("E2E_REQUIRE"), ",") {
		if f = strings.TrimSpace(f); f != "" && !has(t, Feature(f)) {
			t.Fatalf("E2E_REQUIRE names %s, and this build or computer doesn't do it", f)
		}
	}
	var rep report
	t.Cleanup(func() { rep.print(t) }) // after every scenario, parallel ones too
	for _, s := range scenarios {
		t.Run(s.Name, func(t *testing.T) {
			why := ""
			t.Cleanup(func() { rep.add(s.Name, t.Skipped(), t.Failed(), why) })
			for _, f := range s.Needs {
				if !has(t, f) {
					why = "this build or computer doesn't do " + string(f)
					t.Skip(why)
				}
			}
			t.Parallel()
			s.Run(t)
		})
	}
}

// report is what each scenario did, said at the end of the run, so a
// scenario that skipped is seen rather than passing quietly: a list in the
// log, and on CI (GitHub Actions) a warning per skip and a table in the
// job's summary.
type report struct {
	mu   sync.Mutex
	rows []reportRow
}

type reportRow struct {
	name, result, why string
}

func (r *report) add(name string, skipped, failed bool, why string) {
	res := "ran"
	switch {
	case skipped:
		res = "skipped"
		if why == "" {
			why = "the scenario skipped itself"
		}
	case failed:
		res = "failed"
	}
	r.mu.Lock()
	r.rows = append(r.rows, reportRow{name, res, why})
	r.mu.Unlock()
}

func (r *report) print(t *testing.T) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sort.Slice(r.rows, func(i, j int) bool { return r.rows[i].name < r.rows[j].name })
	var b strings.Builder
	n := map[string]int{}
	for _, x := range r.rows {
		n[x.result]++
		fmt.Fprintf(&b, "  %-22s %-8s %s\n", x.name, x.result, x.why)
	}
	fmt.Printf("e2e: %d ran, %d skipped, %d failed\n%s", n["ran"], n["skipped"], n["failed"], b.String())
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return
	}
	for _, x := range r.rows {
		if x.result == "skipped" {
			fmt.Printf("::warning title=e2e scenario skipped::%s: %s\n", x.name, x.why)
		}
	}
	if p := os.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
		var md strings.Builder
		fmt.Fprintf(&md, "### e2e: %d ran, %d skipped, %d failed\n\n| scenario | result | why |\n|---|---|---|\n", n["ran"], n["skipped"], n["failed"])
		for _, x := range r.rows {
			fmt.Fprintf(&md, "| %s | %s | %s |\n", x.name, x.result, x.why)
		}
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			_, _ = f.WriteString(md.String())
			_ = f.Close()
		} else {
			t.Logf("the job summary: %v", err)
		}
	}
}

// ---- the workspace ----

// Machine is a row of GET /local/machines.
type Machine struct {
	Name      string    `json:"name"`
	Reachable bool      `json:"reachable"`
	AwaySince time.Time `json:"awaySince"`
	Waiting   int       `json:"waiting"`
	Address   string    `json:"address"`
	Scope     string    `json:"scope"`
}

// Machines is what the deck says of the other machines.
func (d *Deck) Machines() map[string]Machine {
	d.t.Helper()
	var r struct {
		Name     string
		Machines []Machine
	}
	if code, b := d.API("GET", "/local/machines", nil, &r); code != http.StatusOK {
		d.t.Fatalf("%s: GET /local/machines: %d %s", d.Name, code, b)
	}
	out := map[string]Machine{}
	for _, m := range r.Machines {
		out[m.Name] = m
	}
	return out
}

// MachineNames are the other machines' names, sorted.
func (d *Deck) MachineNames() []string {
	var out []string
	for n := range d.Machines() {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Invite makes a join code on d.
func (d *Deck) Invite() string {
	d.t.Helper()
	var r struct{ Code string }
	if code, b := d.API("POST", "/local/machines/invite", nil, &r); code != http.StatusOK || r.Code == "" {
		d.t.Fatalf("%s: invite: %d %s", d.Name, code, b)
	}
	return r.Code
}

// Join makes newcomer join the workspace of host with the CLI, as a user
// would, and waits until each one reaches the other.
func Join(t *testing.T, host, newcomer *Deck) {
	t.Helper()
	code := host.Invite()
	out := newcomer.MustCLI("machines", "join", host.Device, code)
	if !strings.Contains(out, "joined "+host.Name) {
		t.Fatalf("%s joining %s: %s", newcomer.Name, host.Name, out)
	}
	WaitReachable(t, host, newcomer.Name, true)
	WaitReachable(t, newcomer, host.Name, true)
}

// WaitReachable waits until d sees name as reachable (or out of reach).
func WaitReachable(t *testing.T, d *Deck, name string, want bool) {
	t.Helper()
	// Out of reach: the link waits 40 s without word. Back: a machine
	// that was gone a while is dialled again after up to 60 s.
	timeout := 90 * time.Second
	Eventually(t, timeout, fmt.Sprintf("%s sees %s reachable=%v", d.Name, name, want), func() (bool, string) {
		m, ok := d.Machines()[name]
		return ok && m.Reachable == want, fmt.Sprintf("%+v (known: %v)", m, ok)
	})
}

// ---- agents ----

// Agent is an agent as /v1/state has it.
type Agent struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Tool      string `json:"tool"`
	Status    string `json:"status"`
	Folder    string `json:"folder"`
	Machine   string `json:"machine"`
	Reachable bool   `json:"reachable"`
}

// Agents are the agents the deck shows, its own and other machines'.
func (d *Deck) Agents() []Agent {
	d.t.Helper()
	var st struct{ Agents []Agent }
	if code, b := d.API("GET", "/v1/state", nil, &st); code != http.StatusOK {
		d.t.Fatalf("%s: GET /v1/state: %d %s", d.Name, code, b)
	}
	return st.Agents
}

// AgentTitled is d's own agent with that title (nil: none).
func (d *Deck) AgentTitled(title string) *Agent {
	for _, a := range d.Agents() {
		if a.Title == title && (a.Machine == "" || a.Machine == d.Name) {
			return &a
		}
	}
	return nil
}

// StartShell starts a shell agent on d with the CLI and gives its id.
func (d *Deck) StartShell(title string) string {
	d.t.Helper()
	d.MustCLI("new", d.Work, "-c", "shell", "-t", title, "-d")
	var id string
	Eventually(d.t, 20*time.Second, d.Name+" shows the shell "+title, func() (bool, string) {
		if a := d.AgentTitled(title); a != nil && (a.Machine == "" || a.Machine == d.Name) {
			id = a.ID
			return true, ""
		}
		return false, fmt.Sprint(d.Agents())
	})
	// The agent runs in tmux: the deck must have gone through the stub.
	if !strings.Contains(readFile(filepath.Join(run.root, "stub-calls")), d.tmuxD+"\n") {
		d.t.Fatalf("%s started a shell without calling the tmux stub: it ran another tmux, outside the second fence", d.Name)
	}
	return id
}

// WaitAgentOn waits until d shows the agent titled title from machine on,
// and gives its id there (<id>@<tag>).
func WaitAgentOn(t *testing.T, d *Deck, on, title string) Agent {
	t.Helper()
	var got Agent
	Eventually(t, 30*time.Second, fmt.Sprintf("%s shows %s's agent %q", d.Name, on, title), func() (bool, string) {
		for _, a := range d.Agents() {
			if a.Title == title && a.Machine == on {
				got = a
				return true, ""
			}
		}
		return false, fmt.Sprint(d.Agents())
	})
	return got
}

// WaitFile waits until path exists (an agent's command ran).
func WaitFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	Eventually(t, timeout, path+" exists", func() (bool, string) {
		_, err := os.Stat(path)
		return err == nil, fmt.Sprint(err)
	})
}

// Audit is the deck's audit log.
func (d *Deck) Audit() string {
	b, _ := os.ReadFile(filepath.Join(d.Dir, "audit.log"))
	return string(b)
}

// sameNames fails unless got and want hold the same names.
func sameNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	g, w := slices.Clone(got), slices.Clone(want)
	sort.Strings(g)
	sort.Strings(w)
	if !slices.Equal(g, w) {
		t.Fatalf("%s: %q, want %q", what, g, w)
	}
}
