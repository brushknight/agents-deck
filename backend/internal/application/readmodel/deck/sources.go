package deck

import (
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The sources the snapshot is built from. Agents is the one it can't do
// without; each of the others may be left nil, and then the state has none
// of what it gives (no hats, no accounts, no queue counts, and so on).
//
// A source with one method has a function type beside it (HatFunc, ...), so
// a plain function or a method value can be one.

// Agents is this machine's agents as the store keeps them (store.Store).
type Agents interface {
	// Entries is a copy of every agent, in slot order.
	Entries() []sessions.Entry
	// Names is the deck's name and version, for the state's server part.
	Names() (name, version string)
	// Touch tells every screen the state changed (the stuck watch).
	Touch()
}

// Hats gives an agent its hat by its working folder.
type Hats interface {
	HatFor(cwd string) *model.Hat
}

// Accounts gives a Claude agent its account, from the account it was
// started in or its transcript's folder.
type Accounts interface {
	AccountOf(name, transcript string) *model.Account
}

// Projects gives an agent its project and the project folder it matched,
// by its working folder.
type Projects interface {
	ProjectOf(cwd string) (*model.Project, string)
}

// ProjectIndex is the project with an id, for an agent whose project was
// set by hand or by an agent (nil: none).
type ProjectIndex interface {
	ProjectByID(id string) *model.Project
}

// Queued counts each agent's queued prompts.
type Queued interface {
	QueuedCounts() map[string]int
}

// Pets gives an agent its pet (nil: none, or pets are off).
type Pets interface {
	PetOf(a model.Agent) *model.Pet
}

// Slow says which agents are in background mode and by whom
// (cpuguard.ByGuard or ByYou), and each agent's CPU use while the computer
// is busy.
type Slow interface {
	Slowed() (slowedBy map[string]string, cpu map[string]float64)
}

// Limits is each account's usage limits, as the tools last reported them.
type Limits interface {
	Limits() []model.Limits
}

// Machine is this machine's name: "" without other machines, and then its
// agents carry none.
type Machine interface {
	MachineName() string
}

// Remote is the other machines' agents, shown after this machine's own
// (node.Manager).
type Remote interface {
	RemoteAgents() []model.Agent
}

// StuckRule is how long one of this machine's agents may work or wait with
// no status change before it is stuck (0: never).
type StuckRule interface {
	StuckAfter() time.Duration
}

// HatFunc is a Hats source.
type HatFunc func(cwd string) *model.Hat

func (f HatFunc) HatFor(cwd string) *model.Hat { return f(cwd) }

// AccountFunc is an Accounts source.
type AccountFunc func(name, transcript string) *model.Account

func (f AccountFunc) AccountOf(name, transcript string) *model.Account { return f(name, transcript) }

// ProjectFunc is a Projects source.
type ProjectFunc func(cwd string) (*model.Project, string)

func (f ProjectFunc) ProjectOf(cwd string) (*model.Project, string) { return f(cwd) }

// ProjectByIDFunc is a ProjectIndex source.
type ProjectByIDFunc func(id string) *model.Project

func (f ProjectByIDFunc) ProjectByID(id string) *model.Project { return f(id) }

// QueuedFunc is a Queued source.
type QueuedFunc func() map[string]int

func (f QueuedFunc) QueuedCounts() map[string]int { return f() }

// PetFunc is a Pets source.
type PetFunc func(a model.Agent) *model.Pet

func (f PetFunc) PetOf(a model.Agent) *model.Pet { return f(a) }

// SlowFunc is a Slow source.
type SlowFunc func() (map[string]string, map[string]float64)

func (f SlowFunc) Slowed() (map[string]string, map[string]float64) { return f() }

// LimitsFunc is a Limits source.
type LimitsFunc func() []model.Limits

func (f LimitsFunc) Limits() []model.Limits { return f() }

// MachineColor is this machine's colour in its workspace, 0 to 7: 0
// without other machines (domain/machine ColorsOf).
type MachineColor interface {
	MachineColor() int
}

// MachineColorFunc is a MachineColor source.
type MachineColorFunc func() int

func (f MachineColorFunc) MachineColor() int { return f() }

// MachineFunc is a Machine source.
type MachineFunc func() string

func (f MachineFunc) MachineName() string { return f() }

// RemoteFunc is a Remote source.
type RemoteFunc func() []model.Agent

func (f RemoteFunc) RemoteAgents() []model.Agent { return f() }

// StuckAfterFunc is a StuckRule source.
type StuckAfterFunc func() time.Duration

func (f StuckAfterFunc) StuckAfter() time.Duration { return f() }
