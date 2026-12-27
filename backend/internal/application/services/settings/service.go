// Package settings is the service behind the deck's settings and Claude
// accounts on this computer: every setting as one document, a change to
// some of them, and the account new agents start in and each account's
// colour. The settings live in config.json, read and written through its
// one owner (repository.ConfigRepository); the accounts too, through
// Accounts. Every command and query works on this computer only: the bus
// refuses it from the network, and the management API that sends it is
// never on the network listener.
//
// Start at login, the tray app and the agentctl command are ports
// (ports/out/login, autostart and clilink), shared with the service
// controls (services/control). The rest a change reaches beyond
// config.json (the default Wi-Fi network, the magic trick, the CPU guard,
// the screens) is the management API's, behind Host.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"io"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/accountcolor"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/accountdefault"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/settingsget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/autostart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/login"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// Machine is what a setting turns on this computer through its ports: start
// at login, the tray app with it, and the agentctl command.
type Machine struct {
	Login login.Login
	Tray  autostart.Tray
	CLI   clilink.Link
}

// Host is what a setting reaches beyond config.json and the Machine: the
// running service and its parts. Each part this service can't do here
// says so (false), and the settings answer then says it is off.
type Host interface {
	// The deck's status line in every Claude account's settings.json.
	CanReportUsage() bool
	ReportUsage(on bool) error
	// The magic trick lives in the device registry; HasRegistry is false
	// when there is none. SetMagic tells the screens too.
	HasRegistry() bool
	Magic() devices.Magic
	SetMagic(m devices.Magic) error
	// The default Wi-Fi network boards get on USB. Its password goes to
	// the OS secret store and to boards, never into config.json.
	WifiSSID() string
	CanSetWifi() bool
	SetWifi(ssid, password string, forget bool) error
	SendWifiToUSB() []string // the boards it went to
	// What the running service keeps in memory, told after config.json
	// changed: stuck after, count messages, the screens, the CPU guard.
	StuckAfterChanged(minutes int)
	CountMessagesChanged(on bool)
	Touch()
	GuardChanged(g cpuguard.Setting)
	// NetworkRunning: the network listener runs in this process.
	NetworkRunning() bool
	// ConfigProblem: config.json was broken when the service started ("").
	ConfigProblem() string
	// Demo: a demo deck, which shows your accounts but never changes them.
	Demo() bool
}

// Accounts are the Claude accounts in config.json ("accounts" and
// "account"), changed under its one lock. Either answers ErrNoAccount when
// no account has that name, and changes nothing.
type Accounts interface {
	SetDefault(name string) error
	SetColor(name, color string) error
}

// ErrNoAccount: no account has that name.
var ErrNoAccount = errors.New("no such account")

// Workspace is the workspace's settings, the same on every machine (the
// shared feed, services/records).
type Workspace interface {
	// OnAway is the workspace's onAway; "" while none is set there.
	OnAway() string
	SetOnAway(v string) error
}

// Placement is the workspace's rules for where new agents of a project
// start (the shared feed, services/records).
type Placement interface {
	Placement() placement.Rules
	SetStartOn(machine string) error
	SetStartTag(tag, machine string) error
	// ConfirmRules trusts each rule given that still has the stamp it was
	// shown with, here only; it names the ones it skipped.
	ConfirmRules(want []placement.Confirm) (confirmed []string, skipped []placement.Skipped, err error)
	// DropRules removes each rule given that still has the stamp it was
	// shown with; it names the ones it skipped.
	DropRules(want []placement.Confirm) (dropped []string, skipped []placement.Skipped, err error)
}

// Service runs the settings and accounts commands and the settings query.
type Service struct {
	// Placement keeps where new agents start; nil: this machine is in no
	// workspace, so they start here.
	Placement Placement
	// Machines names the workspace's machines, this one first; a rule may
	// name only them. nil: no workspace.
	Machines func() []string

	// Workspace keeps the workspace settings (onAway); nil: config.json
	// keeps them, for this machine only. Set before the service is used.
	Workspace Workspace
	// WorkspaceOff: the shared feed that keeps the workspace settings
	// can't be opened now (why); changing one is refused rather than
	// written to config.json, which the feed no longer reads. "": not off.
	WorkspaceOff string

	config   repository.ConfigRepository
	host     Host
	machine  Machine
	accounts Accounts
	now      func() time.Time
}

// NewService reads and writes config through config, reaches the rest
// through host, machine and accounts, and reads the time from now.
func NewService(config repository.ConfigRepository, host Host, machine Machine, accounts Accounts, now func() time.Time) *Service {
	return &Service{config: config, host: host, machine: machine, accounts: accounts, now: now}
}

// Register puts every settings command and query on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Get)
	bus.Register(b, s.Patch)
	bus.Register(b, s.AccountDefault)
	bus.Register(b, s.AccountColor)
}

// Get is every setting as one document.
func (s *Service) Get(_ context.Context, _ settingsget.SettingsGetQuery) (Settings, error) {
	return s.Now(), nil
}

// readJSON decodes an optional JSON body of at most max bytes (empty is
// fine), in the words the management API has always used.
func readJSON(body io.Reader, max int64, v any) error {
	if body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(body, max))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("the body is not valid JSON")
	}
	return nil
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// AccountDefault makes an account the one new agents start in.
func (s *Service) AccountDefault(_ context.Context, c accountdefault.AccountDefaultCommand) (struct{}, error) {
	if s.host.Demo() {
		return struct{}{}, refuseDemo()
	}
	return struct{}{}, s.account(c.Account, s.accounts.SetDefault(c.Account))
}

// AccountColor gives an account one of the hat colours.
func (s *Service) AccountColor(_ context.Context, c accountcolor.AccountColorCommand) (struct{}, error) {
	if s.host.Demo() {
		return struct{}{}, refuseDemo()
	}
	var b struct {
		Color string `json:"color"`
	}
	if err := readJSON(c.Body, 1024, &b); err != nil || !oneOf(b.Color, hatColors...) {
		return struct{}{}, refuse(400, "color must be one of the hat colours")
	}
	return struct{}{}, s.account(c.Account, s.accounts.SetColor(c.Account, b.Color))
}

// account answers an account edit, and tells the screens when it went.
func (s *Service) account(name string, err error) error {
	if errors.Is(err, ErrNoAccount) {
		return refuse(404, "no account called "+name)
	}
	if err != nil {
		return refuse(400, err.Error())
	}
	s.host.Touch()
	return nil
}

func refuseDemo() error { return refuse(409, "a demo deck doesn't change your accounts") }
