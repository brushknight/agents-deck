package diagnostics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/diagnosticsget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/logtail"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// ---- fakes -----------------------------------------------------------------------

type fakeFacts struct {
	names []string
	facts deckfacts.Facts
}

func (f fakeFacts) Names() []string        { return f.names }
func (f fakeFacts) Facts() deckfacts.Facts { return f.facts }

// fakeLog is a log of made-up bytes; Tail gives the end of it, as the file
// adapter does.
type fakeLog struct {
	b    []byte
	err  error
	asks []int
}

func (l *fakeLog) Tail(max int) ([]byte, error) {
	l.asks = append(l.asks, max)
	if l.err != nil {
		return nil, l.err
	}
	if len(l.b) > max {
		return l.b[len(l.b)-max:], nil
	}
	return l.b, nil
}

var started = time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
var now = func() time.Time { return started.Add(26*time.Hour + 3*time.Minute) }

func sample() fakeFacts {
	return fakeFacts{
		names: []string{"payments-refactor", "acme-secret", "Kitchen panel", "AcmeGuest", " ab "},
		facts: deckfacts.Facts{
			Version: "0.8.0", Install: "app", Platform: "darwin/arm64", GoVersion: "go1.24.1", Started: started,
			DataDir: "/data", LogFile: "/data/agentd.log",
			Tools: []string{"claude", "codex", "claude", "Orca"},
			Boards: []deckfacts.Board{
				{State: "active", Online: true, Kind: "serial", Model: "LilyGO T4-S3", Firmware: "0.2.0", Connection: "usb"},
				{State: "waiting", Kind: "serial", Type: "t4s3"},
				{State: "active", Kind: "serial"},
				{State: "active", Online: true, Kind: "network"},
				{State: "revoked", Online: true, Kind: "network"},
			},
			Ports:      []string{"registered", "free", "registered"},
			Update:     deckfacts.Update{State: "available", Version: "0.8.1", Error: `get "https://example.com/x": AcmeGuest down at 192.0.2.7`},
			UpdateMode: "notify", ReleaseKey: true, NetworkOn: true,
			Firmware: &deckfacts.Firmware{Version: "0.2.0", Boards: 7},
		},
	}
}

const want = `agents deck diagnostics, 2026-11-11T10:03:00Z
version:   0.8.0 (installed as app)
platform:  darwin/arm64, go1.24.1
up for:    1d 2h
agents:    4 (Orca 1, claude 2, codex 1)
boards:    2 online of 4, 1 waiting for approval
           1 × LilyGO T4-S3 firmware 0.2.0 (usb)
           1 × board
           1 × phone or panel
           1 × t4s3
ports:     free 1, registered 2
network:   on
updates:   available, latest 0.8.1, last check failed: get "…": <name> down at <address> (mode notify, release key yes)
firmware:  release 0.2.0, 7 boards

last 3 lines of the log:
2026/11/10 10:42:07 board "…" connected from <address>
2026/11/10 10:42:08 agent <name> is waiting in <path>
2026/11/10 10:42:15 web: GET /admin/v1/system 200
`

func logOf(lines ...string) *fakeLog { return &fakeLog{b: []byte(strings.Join(lines, "\n") + "\n")} }

func TestReport(t *testing.T) {
	l := logOf(
		`2026/11/10 10:42:07 board "Kitchen panel" connected from 192.0.2.40`,
		`   `,
		`2026/11/10 10:42:08 agent PAYMENTS-refactor is waiting in /Users/someone/dev/acme-secret`,
		`2026/11/10 10:42:15 web: GET /admin/v1/system 200`)
	d, err := NewService(sample(), l, now).Get(context.Background(), diagnosticsget.DiagnosticsGetQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Report != want {
		t.Errorf("report:\n%s\nwant:\n%s", d.Report, want)
	}
	if d.Agents != 4 || d.Boards != 4 || d.Online != 2 || d.Uptime != "1d 2h" || !d.Started.Equal(started) ||
		d.DataDir != "/data" || d.LogFile != "/data/agentd.log" || len(d.Log) != 3 {
		t.Errorf("%+v", d)
	}
	if len(l.asks) != 1 || l.asks[0] != 64<<10 {
		t.Errorf("the log was read %v, want once, its last 64 KiB", l.asks)
	}
}

// With nothing to say: no firmware line, no log section, ports "none".
func TestReportBare(t *testing.T) {
	f := fakeFacts{facts: deckfacts.Facts{Version: "0.8.0", Install: "dev", Platform: "linux/amd64", GoVersion: "go1.24.1",
		Started: started, Update: deckfacts.Update{State: "none"}, UpdateMode: "off"}}
	d, _ := NewService(f, &fakeLog{err: errors.New("no log")}, func() time.Time { return started.Add(59 * time.Second) }).
		Get(context.Background(), diagnosticsget.DiagnosticsGetQuery{})
	want := "agents deck diagnostics, 2026-11-10T08:00:59Z\nversion:   0.8.0 (installed as dev)\nplatform:  linux/amd64, go1.24.1\n" +
		"up for:    1m\nagents:    0\nboards:    0 online of 0, 0 waiting for approval\nports:     none\nnetwork:   off\n" +
		"updates:   none (mode off, release key no)\n"
	if d.Report != want || d.Log == nil || len(d.Log) != 0 {
		t.Errorf("%q\n%#v", d.Report, d.Log)
	}
}

func TestUptime(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0m", 29 * time.Second: "0m", 31 * time.Second: "1m", 59 * time.Minute: "59m", 61 * time.Minute: "1h 1m",
		25 * time.Hour: "1d 1h", 49*time.Hour + 59*time.Minute: "2d 1h",
	} {
		if got := uptime(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

// The tail: the last 40 lines, each redacted and trimmed, blank ones left
// out; a full window's first line is cut, so it goes.
func TestTail(t *testing.T) {
	var lines []string
	for i := range 50 {
		lines = append(lines, fmt.Sprintf("line %02d from acme-secret ", i))
	}
	got, err := NewService(sample(), logOf(lines...), now).Tail(context.Background(), logtail.LogTailQuery{})
	if err != nil || len(got) != LogLines || got[0] != "line 10 from <name>" || got[39] != "line 49 from <name>" {
		t.Fatalf("%d lines: %q, %v", len(got), got, err)
	}

	// 41 lines keep the last 40.
	got, _ = NewService(sample(), logOf(lines[:41]...), now).Tail(context.Background(), logtail.LogTailQuery{})
	if len(got) != LogLines || got[0] != "line 01 from <name>" {
		t.Errorf("41 lines: %d, first %q", len(got), got)
	}

	// A log longer than the window: the window's cut first line goes, even
	// when fewer than 40 lines are left.
	long := strings.Repeat("x", 40<<10) + "\n" + strings.Repeat("y", 30<<10) + "\nlast\n"
	got, _ = NewService(sample(), &fakeLog{b: []byte(long)}, now).Tail(context.Background(), logtail.LogTailQuery{})
	if len(got) != 2 || got[0] != strings.Repeat("y", 30<<10) || got[1] != "last" {
		t.Errorf("long log: %d lines, first %.20q", len(got), got)
	}
	// One line that fills the window is kept.
	one := strings.Repeat("z", 64<<10)
	got, _ = NewService(sample(), &fakeLog{b: []byte(one)}, now).Tail(context.Background(), logtail.LogTailQuery{})
	if len(got) != 1 {
		t.Errorf("one line: %d", len(got))
	}
	// No log, or one that can't be read: no lines, never nil.
	for _, s := range []*Service{NewService(sample(), nil, now), NewService(sample(), &fakeLog{err: errors.New("gone")}, now)} {
		if got, err := s.Tail(context.Background(), logtail.LogTailQuery{}); err != nil || got == nil || len(got) != 0 {
			t.Errorf("%#v %v", got, err)
		}
	}
}

// Made-up secrets in the log never come out: names, folders, addresses,
// e-mails, MACs, hosts and quoted text.
func TestTailLeavesOutNames(t *testing.T) {
	l := logOf(
		`connected to AcmeGuest from 192.0.2.40:7341 and fe80::1c2d:3e4f:5a6b:7c8d`,
		`mail someone@example.com from studio-7.local, mac 02:00:00:00:00:99`,
		`said "rotate the keys" in C:\Users\someone\acme-secret\notes.txt`,
		`kitchen PANEL went away`)
	got, _ := NewService(sample(), l, now).Tail(context.Background(), logtail.LogTailQuery{})
	all := strings.ToLower(strings.Join(got, "\n"))
	for _, secret := range []string{"acmeguest", "192.0.2", "fe80", "someone", "example.com", "studio-7", "02:00", "rotate", "acme-secret", "kitchen panel"} {
		if strings.Contains(all, secret) {
			t.Errorf("the tail holds %q:\n%s", secret, all)
		}
	}
	if !strings.Contains(all, "<address>") || !strings.Contains(all, "<host>") || !strings.Contains(all, "<mac>") || !strings.Contains(all, "<email>") {
		t.Errorf("%s", all)
	}
}

// ---- the bus: scope, surface and the audit -----------------------------------------

// recAudit keeps each audit line as "<caller> <action>".
type recAudit struct{ lines []string }

func (a *recAudit) Command(_ context.Context, by access.Caller, action string, _ error) {
	a.lines = append(a.lines, by.String()+" "+action)
}

type callerCase struct{ c access.Caller }

func network(name string, s access.Scope) callerCase {
	return callerCase{access.Caller{Kind: access.KindDevice, Name: name}.Holding(s, access.Network)}
}
func networkToken(name string, s access.Scope) callerCase {
	return callerCase{access.Token(name, "").Holding(s, access.Network)}
}
func here(s access.Scope) callerCase {
	return callerCase{access.Caller{Kind: access.KindLocal}.Holding(s, access.Local)}
}
func web() callerCase {
	return callerCase{access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)}
}

func newBus(a bus.Audit) *bus.Bus {
	b := bus.New(nil, a, nil)
	Register(b, NewService(sample(), logOf("a line"), now))
	return b
}

func TestQueriesAreLocalAndAdmin(t *testing.T) {
	for _, m := range newBus(nil).Messages() {
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s: needs %s on %s, want admin, local", m.Name(), m.Need(), m.Surface())
		}
	}
	if (diagnosticsget.DiagnosticsGetQuery{}).Name() != "GET /admin/v1/diagnostics" || bus.Action(logtail.LogTailQuery{}) != "GET /admin/v1/diagnostics" {
		t.Error("audit actions")
	}
}

// From the network, even with admin, each query is refused and audited
// once; from this computer it is answered and not audited.
func TestRefusedFromTheNetwork(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		by    callerCase
		local bool // refused as local-only
		ok    bool
	}{
		{"device with admin", network("desk-panel", "admin"), true, false},
		{"token with admin", networkToken("ci", "admin"), true, false},
		{"device with view", network("desk-panel", "view"), false, false},
		{"this computer with view", here("view"), false, false},
		{"this computer with act", here("act"), false, false},
		{"this computer", here("admin"), false, true},
		{"the dashboard", web(), false, true},
	} {
		a := &recAudit{}
		b := newBus(a)
		_, err1 := bus.Ask[diagnosticsget.DiagnosticsGetQuery, Diagnostics](ctx, b, diagnosticsget.DiagnosticsGetQuery{Caller: c.by.c})
		_, err2 := bus.Ask[logtail.LogTailQuery, []string](ctx, b, logtail.LogTailQuery{Caller: c.by.c})
		for _, err := range []error{err1, err2} {
			switch {
			case c.ok && err != nil:
				t.Errorf("%s: %v", c.name, err)
			case !c.ok && !errors.Is(err, apperrors.ErrForbidden) && !errors.Is(err, apperrors.ErrLocalOnly):
				t.Errorf("%s: not refused: %v", c.name, err)
			case !c.ok && c.local != errors.Is(err, apperrors.ErrLocalOnly):
				t.Errorf("%s: %v", c.name, err)
			}
		}
		want := 0
		if !c.ok {
			want = 2
		}
		if len(a.lines) != want {
			t.Errorf("%s: %d audit lines, want %d: %q", c.name, len(a.lines), want, a.lines)
		}
		for _, l := range a.lines {
			if l != c.by.c.String()+" GET /admin/v1/diagnostics" {
				t.Errorf("%s: audit line %q", c.name, l)
			}
		}
	}
}
