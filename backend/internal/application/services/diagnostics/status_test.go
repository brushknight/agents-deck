package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// The status line counts every board but a revoked one; of those, the ones
// waiting for approval, the ones online, and the ones with a firmware
// update this build can install (offered, and a release or a build made
// here); and the new ports. Its JSON keeps the shape the tray app reads.
func TestStatusOf(t *testing.T) {
	started := time.Date(2026, 12, 1, 9, 30, 15, 987654321, time.FixedZone("x", 3600))
	st := deckfacts.Status{Version: "0.8.0", Platform: "darwin/arm64", Install: "app", Started: started,
		Boards: []deckfacts.StatusBoard{
			{State: "approved", Online: true, Offered: true, Firmware: "update"},
			{State: "approved", Online: false, Offered: true, Firmware: "local"},
			{State: "approved", Online: true, Offered: true, Firmware: "nokey"},
			{State: "approved", Online: true, Offered: false, Firmware: "update"},
			{State: "waiting", Online: true},
			{State: "revoked", Online: true, Offered: true, Firmware: "update"},
		},
		Ports:  []string{"new", "registered", "new", "other"},
		Update: deckfacts.Update{State: "available", Version: "0.8.1", Error: "not shown"},
	}
	b, _ := json.Marshal(StatusOf(st))
	want := `{"version":"0.8.0","platform":"darwin/arm64","install":"app","started":"2026-12-01T08:30:15Z",` +
		`"boards":{"online":4,"total":5,"pending":1},"ports":{"new":2},"update":{"state":"available","version":"0.8.1"},` +
		`"firmware_updates":2}`
	if string(b) != want {
		t.Errorf("status:\n%s\nwant:\n%s", b, want)
	}
	st.CPU, st.ConfigProblem = &cpuguard.State{Available: true, Busy: true, Limit: 80}, "config.json: made-up problem"
	s := StatusOf(st)
	if s.CPU == nil || !s.CPU.Busy || s.ConfigProblem != "config.json: made-up problem" {
		t.Errorf("cpu and config: %+v", s)
	}
}

// tmux silent for a second or two is the computer being busy; for 30
// seconds or more the status line says so, in your words.
func TestStatusOfTmuxNotAnswering(t *testing.T) {
	for _, c := range []struct {
		quiet time.Duration
		want  string
	}{
		{0, ""},
		{29 * time.Second, ""},
		{30 * time.Second, "tmux not answering for 1 minute: "},
		{3 * time.Minute, "tmux not answering for 3 minutes: "},
	} {
		got := StatusOf(deckfacts.Status{TmuxQuiet: c.quiet}).TmuxProblem
		if c.want == "" && got != "" || c.want != "" && !strings.HasPrefix(got, c.want) {
			t.Errorf("%s: %q, want %q...", c.quiet, got, c.want)
		}
	}
	b, _ := json.Marshal(StatusOf(deckfacts.Status{TmuxQuiet: time.Minute}))
	if !strings.Contains(string(b), `"tmuxProblem":"tmux not answering for 1 minute: `) {
		t.Errorf("json: %s", b)
	}
}

func TestStatusClockProblem(t *testing.T) {
	st := deckfacts.Status{Clocks: deckfacts.ClockFacts{Peers: []deckfacts.PeerClock{{Machine: "attic", Skew: -3 * time.Minute, Skewed: true}}}}
	if got := StatusOf(st).ClockProblem; !strings.HasPrefix(got, "attic's clock is 3 minutes behind this machine's: ") {
		t.Errorf("clockProblem = %q", got)
	}
	st.Clocks.Peers[0].Skewed = false
	if got := StatusOf(st).ClockProblem; got != "" {
		t.Errorf("not skewed, yet clockProblem = %q", got)
	}
}

// A refused machine and this machine's own readings ahead are named even
// with wall clocks that agree: that is the case of a date wrong at start
// and fixed since.
func TestClockProblemRefusedAndAhead(t *testing.T) {
	got := ClockProblemOf(deckfacts.ClockFacts{Peers: []deckfacts.PeerClock{{Machine: "laptop", Skew: 0, Refused: 3 * time.Hour}}})
	if !strings.HasPrefix(got, "laptop's clock readings are 3 hours ahead of this machine's clock (its date was wrong at some point): this machine doesn't take them in until real time catches up, in 3 hours") {
		t.Errorf("refused: %q", got)
	}
	got = ClockProblemOf(deckfacts.ClockFacts{Ahead: 3 * time.Hour})
	if !strings.HasPrefix(got, "this machine's clock readings are 3 hours ahead of its own clock (its date was wrong at some point): other machines don't take them in") {
		t.Errorf("ahead: %q", got)
	}
	if got := ClockProblemOf(deckfacts.ClockFacts{Ahead: time.Minute}); got != "" { // a restart's SaveAhead, under MaxAhead
		t.Errorf("a minute ahead, yet: %q", got)
	}
}
