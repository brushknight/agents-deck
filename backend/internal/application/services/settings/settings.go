package settings

import (
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"math"
	"slices"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/hats"
	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
	"github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// Notification and update modes.
const (
	NotifyOff       = "off"       // never
	NotifyAttention = "attention" // when an agent needs you
	NotifyFinished  = "finished"  // also when one finishes

	RestoreAsk  = "ask"
	RestoreAuto = "auto"

	SessionsPick = "pick" // Claude sessions started elsewhere join when you add them
	SessionsAuto = "auto" // each one joins the deck by itself

	OnAwayAsk     = "ask"     // a card asks what to do when a machine is out of reach for a while
	OnAwayNothing = "nothing" // nothing is asked
)

// Stuck after, in minutes (config.json "stuckAfter"; 0 turns it off).
const (
	MinStuckAfter = 5    // minutes
	MaxStuckAfter = 1440 // a day
)

// ValidStuckMinutes: 0 (never), or MinStuckAfter to MaxStuckAfter.
func ValidStuckMinutes(m int) bool { return m == 0 || m >= MinStuckAfter && m <= MaxStuckAfter }

// StuckAfterOf is "stuck after" in cfg, in minutes; a missing or bad value
// is the default.
func StuckAfterOf(cfg map[string]any) int {
	v, ok := cfg["stuckAfter"].(float64)
	if !ok || v != math.Trunc(v) || !ValidStuckMinutes(int(v)) {
		return int(deck.DefaultStuckAfter / time.Minute)
	}
	return int(v)
}

// CountMessagesOf is "countMessages" in cfg: whether messages between
// Claude sessions count as traffic; on when missing or bad.
func CountMessagesOf(cfg map[string]any) bool { return boolean(cfg, "countMessages", true) }

var hatColors = hats.Colors

func refuse(status int, reason string) error { return apperrors.Refuse(status, reason) }

// Settings is GET /admin/v1/settings: every setting as one document.
type Settings struct {
	// StartAtLogin is nil where this platform has no way to start the
	// service at login; LoginNote says what is off about it.
	StartAtLogin *bool  `json:"startAtLogin"`
	LoginKind    string `json:"loginKind,omitempty"`
	LoginNote    string `json:"loginNote,omitempty"`
	// TrayAtLogin: the tray app starts at login too (Linux, when it is
	// installed); absent where Start when I log in covers only the service.
	TrayAtLogin *bool `json:"trayAtLogin,omitempty"`

	Notifications string `json:"notifications"` // off | attention | finished
	Sound         bool   `json:"sound"`
	Restore       string `json:"restore"`  // ask | auto
	Sessions      string `json:"sessions"` // pick | auto: Claude sessions started outside the deck
	// UsageEverySession: every Claude session reports its usage limits,
	// through the deck's status line in each account's settings.json.
	UsageEverySession bool   `json:"usageEverySession"`
	Updates           string `json:"updates"` // notify | auto | off
	Pets              bool   `json:"pets"`    // Agent pets: every agent gets a pet that eats its tokens
	// The pets' levels (config.json "pets": {"firstLevel", "step"}): the
	// tokens for level 1, and how many times that each level after needs
	// of the one before.
	PetFirstLevel int64   `json:"petFirstLevel"`
	PetStep       float64 `json:"petStep"`

	// StuckAfterMinutes: an agent working or waiting with no status change
	// for this long is stuck; 0 = never.
	StuckAfterMinutes int `json:"stuckAfterMinutes"`
	// CountMessages: whether messages between Claude sessions count as
	// traffic (read from the receiver's transcript; never their text).
	CountMessages bool `json:"countMessages"`

	// Network: paired boards and phones may connect over the network
	// (config.json deviceAddr). NetworkRunning is what this run of the
	// service does: a change applies when it restarts.
	Network        bool `json:"network"`
	NetworkRunning bool `json:"networkRunning"`
	// ConfigProblem: config.json was broken when the service started. Network
	// then says off: the file can't say otherwise.
	ConfigProblem string `json:"configProblem,omitempty"`

	// Magic: the magic trick (off by default). The giver and the receiver
	// are device names (/admin/v1/devices; the receiver needs "motion").
	Magic devices.Magic `json:"magic"`

	// CPUGuard: what the deck does when the computer is busy (cpuguard).
	CPUGuard cpuguard.Setting `json:"cpuGuard"`

	// Wifi is the network boards get on USB. Its password is never sent back.
	Wifi struct {
		SSID string `json:"ssid"`
	} `json:"wifi"`

	CLI clilink.State `json:"cli"`

	// OnAway: what the screens do when another machine of the workspace
	// is out of reach for a while, "ask" or "nothing". A workspace
	// setting: the same on every machine.
	OnAway string `json:"onAway"`

	// StartOn is the machine new agents of a project start on when it
	// has a folder there; "" for the machine they are started from. A
	// workspace setting (placement.Rules).
	StartOn string `json:"startOn"`
	// StartByTag sends the agents of projects with a tag to a machine.
	StartByTag map[string]string `json:"startByTag"`
	// StartRules is each of those rules with who set it and when, and
	// whether this machine trusts it (StartRule).
	StartRules []StartRule `json:"startRules"`
}

// StartRule is one placement rule as GET /admin/v1/settings shows it.
type StartRule struct {
	Rule    string `json:"rule"`          // its register: "startOn" or "startByTag/<tag>"
	Tag     string `json:"tag,omitempty"` // "" for startOn
	Machine string `json:"machine"`
	// By is the machine its stamp names: what the shared feed says, which
	// another machine can write until entries are signed, so never proof.
	By    string          `json:"by,omitempty"`
	At    int64           `json:"at,omitempty"` // when, by that stamp, Unix milliseconds
	Stamp clock.Timestamp `json:"stamp"`        // to confirm it as shown (confirmStartRules)
	// Confirmed: this machine set the rule or the person here confirmed it
	// (kept on this machine), so it may move a start of a project that has
	// a folder here. Any other rule only moves starts of projects with no
	// folder here.
	Confirmed bool `json:"confirmed"`
	// Unknown: the machine it names isn't in the workspace now, so it
	// never matches; Note says so in words ("home-1 is not in this
	// workspace: this rule never matches").
	Unknown bool   `json:"unknown,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Now is every setting as config.json and this computer have it now.
func (s *Service) Now() Settings {
	cfg := s.config.Read()
	var st Settings
	if s.machine.Login.Available() {
		reg := s.machine.Login.Registration()
		on := reg.Registered
		st.StartAtLogin, st.LoginKind, st.LoginNote = &on, reg.Kind, reg.Note
	}
	if s.machine.Tray.Available() {
		on := s.machine.Tray.Enabled()
		st.TrayAtLogin = &on
	}
	problem := s.host.ConfigProblem()
	st.Notifications = str(cfg, "notifications", NotifyAttention)
	st.Sound = boolean(cfg, "sound", false)
	st.Restore = str(cfg, "restore", RestoreAsk)
	if st.Restore != RestoreAuto {
		st.Restore = RestoreAsk
	}
	if st.Sessions = str(cfg, "sessions", SessionsPick); st.Sessions != SessionsAuto {
		st.Sessions = SessionsPick
	}
	st.Updates = str(cfg, "updates", update.ModeNotify)
	st.UsageEverySession = boolean(cfg, "usageEverySession", false)
	pc := pets.ConfigOf(cfg["pets"])
	st.Pets, st.PetFirstLevel, st.PetStep = pc.On, pc.FirstLevel, pc.Step
	st.CPUGuard = cpuguard.FromConfig(cfg["cpuGuard"])
	st.StuckAfterMinutes = StuckAfterOf(cfg)
	st.CountMessages = CountMessagesOf(cfg)
	st.Network = str(cfg, "deviceAddr", ":7341") != "" && problem == ""
	st.ConfigProblem = problem
	st.NetworkRunning = s.host.NetworkRunning()
	st.Wifi.SSID = s.host.WifiSSID()
	st.CLI = s.machine.CLI.State()
	st.OnAway = OnAwayOf(cfg, s.Workspace)
	st.StartByTag = map[string]string{}
	st.StartRules = []StartRule{}
	if s.Placement != nil {
		r := s.Placement.Placement()
		st.StartOn = r.Default
		for t, m := range r.Tags {
			st.StartByTag[t] = m
		}
		st.StartRules = s.startRules(r)
	}
	if s.host.HasRegistry() {
		st.Magic = s.host.Magic().WithDefaults()
	}
	return st
}

// OnAwayOf is the workspace's onAway: what the workspace settings hold
// (w, nil for none), else config.json's (kept before the shared feed, or
// on a deck without one), else "ask".
func OnAwayOf(cfg map[string]any, w Workspace) string {
	if w != nil {
		if v := w.OnAway(); oneOf(v, OnAwayAsk, OnAwayNothing) {
			return v
		}
	}
	if v := str(cfg, "onAway", ""); oneOf(v, OnAwayAsk, OnAwayNothing) {
		return v
	}
	return OnAwayAsk
}

func str(cfg map[string]any, key, def string) string {
	if v, ok := cfg[key].(string); ok {
		return v
	}
	return def
}

func boolean(cfg map[string]any, key string, def bool) bool {
	if v, ok := cfg[key].(bool); ok {
		return v
	}
	return def
}

// startRules lists r's rules, startOn first then by tag, with who set each.
func (s *Service) startRules(r placement.Rules) []StartRule {
	var machines []string
	if s.Machines != nil {
		machines = s.Machines()
	}
	rule := func(tag, m string) StartRule {
		out := StartRule{Rule: "startOn", Tag: tag, Machine: m, Confirmed: true, Unknown: !slices.Contains(machines, m)}
		if tag != "" {
			out.Rule = "startByTag/" + tag
		}
		if out.Unknown {
			out.Note = placement.NotHere(m) + ": this rule never matches"
		}
		if w, ok := r.Writers[tag]; ok && w.Machine != "" {
			out.By, out.Confirmed, out.Stamp = w.Machine, w.Trusted, w.Stamp
			if w.Key != "" {
				out.Rule = w.Key
			}
			if !w.At.IsZero() {
				out.At = w.At.UnixMilli()
			}
		}
		return out
	}
	out := []StartRule{}
	if r.Default != "" {
		out = append(out, rule("", r.Default))
	}
	tags := make([]string, 0, len(r.Tags))
	for t := range r.Tags {
		tags = append(tags, t)
	}
	slices.Sort(tags)
	for _, t := range tags {
		out = append(out, rule(t, r.Tags[t]))
	}
	return out
}
