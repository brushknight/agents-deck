package cpuguard

import (
	"reflect"
	"testing"
	"time"
)

const start = "Mon Nov 23 10:00:00 2026"

func p(pid, ppid int, tty string, cpu float64, comm string) Process {
	return Process{PID: pid, PPID: ppid, TTY: tty, CPU: cpu, Start: start, Comm: comm}
}

// Group puts processes on the agents' terminals and never counts pid 1,
// the service (self), its children or any agentctl.
func TestGroup(t *testing.T) {
	agents := []Terminal{{TTY: "/dev/ttys003", ID: "a1", Title: "one"}, {TTY: "ttys004", ID: "a2", Title: "two"}, {TTY: "/dev/ttys009", ID: "idle"}}
	list := []Process{
		p(1, 0, "ttys003", 99, "/sbin/launchd"),
		p(600, 1, "ttys003", 99, "/usr/local/bin/agentctl"), // self
		p(601, 600, "ttys003", 99, "/usr/sbin/iostat"),      // the service's child
		p(602, 1, "ttys003", 99, "/opt/x/agentctl"),         // a hook
		p(700, 690, "ttys003", 30, "claude"),
		p(701, 700, "ttys003", 6, "go"),
		p(710, 690, "ttys004", 33.3, "claude"),
		p(800, 1, "??", 300, "/Applications/Example.app/Contents/MacOS/Example"),
	}
	v := Group(agents, list, 600, 10)
	if got := pids(v.Procs["a1"]); !reflect.DeepEqual(got, []int{700, 701}) {
		t.Errorf("a1's processes %v", got)
	}
	if got := pids(v.Procs["a2"]); !reflect.DeepEqual(got, []int{710}) {
		t.Errorf("a2's processes %v", got)
	}
	if want := map[string]float64{"a1": 3.6, "a2": 3.3, "idle": 0}; !reflect.DeepEqual(v.CPU, want) {
		t.Errorf("cpu %v, want %v", v.CPU, want)
	}
	if len(v.Alive) != len(list) || v.Alive[1] != start || v.Alive[800] != start {
		t.Errorf("alive %v", v.Alive)
	}
	if len(v.Agents) != 3 || v.Agents["a1"].Title != "one" {
		t.Errorf("agents %v", v.Agents)
	}
}

func pids(ps []Process) []int {
	var out []int
	for _, p := range ps {
		out = append(out, p.PID)
	}
	return out
}

// Pick: the heaviest agent from SlowFrom up, one per window, SlowCap in a
// spell, never one taken, a tie to the smaller id.
func TestPick(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	set := Default() // 2m
	none := func(string) bool { return false }
	for _, c := range []struct {
		name     string
		picks    int
		lastPick time.Time
		cpu      map[string]float64
		taken    func(string) bool
		want     string
	}{
		{"the heaviest", 0, time.Time{}, map[string]float64{"a": 10, "b": 30, "c": 20}, none, "b"},
		{"exactly SlowFrom counts", 0, time.Time{}, map[string]float64{"a": 5}, none, "a"},
		{"under SlowFrom doesn't", 0, time.Time{}, map[string]float64{"a": 4.9}, none, ""},
		{"a tie goes to the smaller id", 0, time.Time{}, map[string]float64{"b": 30, "a": 30}, none, "a"},
		{"taken is skipped", 0, time.Time{}, map[string]float64{"a": 10, "b": 30}, func(id string) bool { return id == "b" }, "a"},
		{"the next one inside the window: none", 1, now.Add(-2*time.Minute + time.Second), map[string]float64{"a": 50}, none, ""},
		{"the next one a window on", 1, now.Add(-2 * time.Minute), map[string]float64{"a": 50}, none, "a"},
		{"the cap", SlowCap, now.Add(-time.Hour), map[string]float64{"a": 50}, none, ""},
		{"one under the cap", SlowCap - 1, now.Add(-time.Hour), map[string]float64{"a": 50}, none, "a"},
		{"no agents", 0, time.Time{}, map[string]float64{}, none, ""},
	} {
		if got := Pick(set, now, c.picks, c.lastPick, c.cpu, c.taken); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A process that ended, or whose pid was reused (another start time), is
// forgotten and never resumed by its old record.
func TestForgetRunningResume(t *testing.T) {
	recorded := map[int]string{700: start, 701: start, 702: start}
	alive := map[int]string{700: start, 702: "Tue Nov 24 09:00:00 2026", 703: start}
	if got := Running(recorded, alive); !reflect.DeepEqual(got, []int{700}) {
		t.Errorf("running %v", got)
	}
	v := View{Alive: alive, Procs: map[string][]Process{"a1": {p(703, 700, "ttys003", 1, "go"), p(700, 690, "ttys003", 1, "claude")}}}
	if got := Resume(recorded, v, "a1"); !reflect.DeepEqual(got, []int{700, 703}) {
		t.Errorf("resume %v (the reused 702 and the ended 701 never)", got)
	}
	if got := Resume(recorded, v, "nobody"); !reflect.DeepEqual(got, []int{700}) {
		t.Errorf("resume with no terminal %v", got)
	}
	Forget(recorded, alive)
	if !reflect.DeepEqual(recorded, map[int]string{700: start}) {
		t.Errorf("after forget %v", recorded)
	}
}

// After a crash only what still runs with the same start comes back to full
// speed: never a vanished process, a reused pid, pid 1 or the deck.
func TestRecover(t *testing.T) {
	list := []Process{p(1, 0, "??", 0, "launchd"), p(600, 1, "??", 0, "agentctl"), p(601, 600, "??", 0, "iostat"),
		p(700, 690, "ttys003", 0, "claude"), {PID: 702, Start: "later", Comm: "go"}, p(703, 1, "??", 0, "/x/agentctl")}
	records := []Record{{700, start}, {701, start}, {702, start}, {1, start}, {600, start}, {601, start}, {703, start}, {0, ""}, {-1, ""}}
	if got := Recover(records, list, 600); !reflect.DeepEqual(got, []int{700}) {
		t.Errorf("recover %v", got)
	}
}

func TestSlowable(t *testing.T) {
	for _, c := range []struct {
		p    Process
		want bool
	}{{p(0, 0, "", 0, "x"), false}, {p(1, 0, "", 0, "launchd"), false}, {p(2, 1, "", 0, "x"), true},
		{p(600, 1, "", 0, "x"), false}, {p(601, 600, "", 0, "x"), false}, {p(5, 1, "", 0, "/usr/local/bin/agentctl"), false}} {
		if got := Slowable(c.p, 600); got != c.want {
			t.Errorf("Slowable(%+v) = %v", c.p, got)
		}
	}
}
