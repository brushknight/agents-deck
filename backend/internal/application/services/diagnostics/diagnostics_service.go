// Package diagnostics is the service behind the diagnostics queries: the
// report behind Copy a report, the tail of the log, and agentctl doctor's
// checks. Every one works on this computer only (the bus refuses them from
// the network). It reads through ports and never opens a file itself.
package diagnostics

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/diagnosticsget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/logtail"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/deckfacts"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/logfile"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/diagnostics"
)

// Diagnostics is GET /admin/v1/diagnostics: the report behind Copy a report,
// and the tail of the log. Both leave out project names, folders, prompts,
// agent and device names, user and host names, networks and addresses:
// only versions, the platform, counts and board models stay.
type Diagnostics struct {
	Report  string    `json:"report"`
	Log     []string  `json:"log"`
	Started time.Time `json:"started"`
	Uptime  string    `json:"uptime"`
	Agents  int       `json:"agents"`
	Online  int       `json:"boardsOnline"`
	Boards  int       `json:"boards"`
	// Where the service keeps its files: shown on this computer only, never
	// part of the report.
	DataDir string `json:"dataDir"`
	LogFile string `json:"logFile"`
}

// LogLines is how many lines of the log the report carries.
const LogLines = 40

// logWindow is how much of the log's end is read for them.
const logWindow = 64 << 10

// Service answers the diagnostics queries.
type Service struct {
	facts deckfacts.Source
	log   logfile.Log // nil: no log
	now   func() time.Time
}

// NewService reads the deck through facts and the log through log (nil:
// there is none); now is the clock.
func NewService(facts deckfacts.Source, log logfile.Log, now func() time.Time) *Service {
	return &Service{facts: facts, log: log, now: now}
}

// Register puts the report and the log tail on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Get)
	bus.Register(b, s.Tail)
}

// Get builds the report.
func (s *Service) Get(_ context.Context, _ diagnosticsget.DiagnosticsGetQuery) (Diagnostics, error) {
	red := rule.NewRedactor(s.facts.Names())
	f := s.facts.Facts()
	d := Diagnostics{Started: f.Started.UTC(), Uptime: uptime(s.now().Sub(f.Started)), DataDir: f.DataDir, LogFile: f.LogFile}
	tools := map[string]int{}
	for _, t := range f.Tools {
		d.Agents++
		tools[t]++
	}
	models := map[string]int{}
	pending := 0
	for _, row := range f.Boards {
		if row.State == "revoked" {
			continue
		}
		d.Boards++
		if row.Online {
			d.Online++
		}
		if row.State == "waiting" {
			pending++
		}
		m := "phone or panel"
		if row.Kind == "serial" {
			m = row.Model
			if m == "" {
				m = row.Type
			}
			if m == "" {
				m = "board"
			}
			if row.Firmware != "" {
				m += " firmware " + row.Firmware
			}
			if row.Connection != "" {
				m += " (" + row.Connection + ")"
			}
		}
		models[m]++
	}
	portCount := map[string]int{}
	for _, p := range f.Ports {
		portCount[p]++
	}

	var b strings.Builder
	fmt.Fprintf(&b, "agents deck diagnostics, %s\n", s.now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "version:   %s (installed as %s)\n", f.Version, f.Install)
	fmt.Fprintf(&b, "platform:  %s, %s\n", f.Platform, f.GoVersion)
	fmt.Fprintf(&b, "up for:    %s\n", d.Uptime)
	fmt.Fprintf(&b, "agents:    %d%s\n", d.Agents, counts(tools))
	fmt.Fprintf(&b, "boards:    %d online of %d, %d waiting for approval\n", d.Online, d.Boards, pending)
	for _, m := range sortedKeys(models) {
		fmt.Fprintf(&b, "           %d × %s\n", models[m], m)
	}
	ports := strings.Trim(counts(portCount), " ()")
	if ports == "" {
		ports = "none"
	}
	fmt.Fprintf(&b, "ports:     %s\n", ports)
	net := "off"
	if f.NetworkOn {
		net = "on"
	}
	fmt.Fprintf(&b, "network:   %s\n", net)
	upd := f.Update.State
	if f.Update.Version != "" {
		upd += ", latest " + f.Update.Version
	}
	if f.Update.Error != "" {
		upd += ", last check failed: " + red.Clean(rule.Secrets(f.Update.Error))
	}
	fmt.Fprintf(&b, "updates:   %s (mode %s, release key %s)\n", upd, f.UpdateMode, yesNo(f.ReleaseKey))
	if f.Firmware != nil {
		fmt.Fprintf(&b, "firmware:  release %s, %d boards\n", f.Firmware.Version, f.Firmware.Boards)
	}
	// Everything above is versions, counts and board models; only the log
	// (and the error above) can hold names or keys, so only they are
	// redacted.
	d.Log = s.tail(red)
	if len(d.Log) > 0 {
		fmt.Fprintf(&b, "\nlast %d lines of the log:\n", len(d.Log))
		for _, l := range d.Log {
			b.WriteString(l + "\n")
		}
	}
	d.Report = b.String()
	return d, nil
}

// Tail is the last lines of the log, redacted.
func (s *Service) Tail(_ context.Context, _ logtail.LogTailQuery) ([]string, error) {
	return s.tail(rule.NewRedactor(s.facts.Names())), nil
}

// tail is the last LogLines lines of the log, redacted and trimmed; none
// when there is no log to read. Keys and tokens go first, from the whole
// window, so a private key block over several lines goes whole; then the
// first line of a full window, which is cut, is dropped; then names go
// from each line that is left.
func (s *Service) tail(red rule.Redactor) []string {
	out := []string{}
	if s.log == nil {
		return out
	}
	b, err := s.log.Tail(logWindow)
	if err != nil {
		return out
	}
	lines := strings.Split(strings.TrimRight(rule.Secrets(string(b)), "\n"), "\n")
	if len(b) == logWindow && len(lines) > 1 {
		lines = lines[1:] // the first one is cut
	}
	if len(lines) > LogLines {
		lines = lines[len(lines)-LogLines:]
	}
	for _, l := range lines {
		if l = strings.TrimSpace(red.Clean(l)); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

func counts(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	var parts []string
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func uptime(d time.Duration) string {
	d = d.Round(time.Minute)
	days := int(d.Hours()) / 24
	h := int(d.Hours()) % 24
	m := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, h)
	case h > 0:
		return fmt.Sprintf("%dh %dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}
