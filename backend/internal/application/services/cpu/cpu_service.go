// Package cpu is the CPU page's service (the management API): how much CPU
// the service, its helpers and the whole machine use, who uses it most,
// Send them now (the CPU guard lets held prompts go), and Slow it and Full
// speed (background mode for one agent). Each needs admin and is marked
// Local. A refusal is an apperrors.Refusal with the status the API has
// always answered.
package cpu

import (
	"context"
	"errors"
	"strconv"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/cpurelease"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/cpuslow"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/cpuget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/cpumeter"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
)

// Deps is what the service works with, as it is when a call runs. A nil
// Guard or Slower answer: this service has none.
type Deps struct {
	Meter  cpumeter.Meter
	Guard  func() cpumeter.Guard
	Slower func() cpumeter.Slower
}

// Service is the CPU page's service.
type Service struct{ d Deps }

// NewService is the service over d.
func NewService(d Deps) *Service { return &Service{d: d} }

// Register puts the CPU page's query and commands on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Get)
	bus.Register(b, s.Release)
	bus.Register(b, s.Slow)
	bus.Register(b, s.FullSpeed)
}

// MaxTop caps how many users ?top= lists.
const MaxTop = 50

// Get is the CPU page: the service's use, the machine's, and with Top its
// biggest users (at most MaxTop).
func (s *Service) Get(_ context.Context, q cpuget.CPUGetQuery) (cpumeter.Report, error) {
	if !s.d.Meter.Counts() {
		return cpumeter.Report{}, apperrors.Refuse(404, "this service doesn't count its CPU use")
	}
	var n int
	if q.Top != "" {
		var err error
		if n, err = strconv.Atoi(q.Top); err != nil || n < 1 {
			return cpumeter.Report{}, apperrors.Refuse(400, "top: how many users to list, 1 or more")
		}
	}
	rep := s.d.Meter.Report()
	if n > 0 {
		top, ok := s.d.Meter.Top(min(n, MaxTop))
		if !ok {
			top = cpumeter.Top{Why: "this service doesn't list who uses the CPU", Users: []cpumeter.User{}}
		}
		rep.Top = &top
	}
	return rep, nil
}

// Release is Send them now; it answers the guard as it is then.
func (s *Service) Release(_ context.Context, _ cpurelease.CPUReleaseCommand) (cpuguard.State, error) {
	g := s.d.Guard()
	if g == nil {
		return cpuguard.State{}, apperrors.Refuse(404, "this service has no CPU guard")
	}
	g.Release()
	st, _ := g.State()
	return st, nil
}

// Slow is Slow it: background mode for the agent while the computer is
// busy. It answers the guard, as Release does.
func (s *Service) Slow(_ context.Context, c cpuslow.CPUSlowCommand) (cpuguard.State, error) {
	return s.slow(c.AgentID, true)
}

// FullSpeed is Full speed: the agent out of background mode until the
// next busy spell.
func (s *Service) FullSpeed(_ context.Context, c cpuslow.CPUFullSpeedCommand) (cpuguard.State, error) {
	return s.slow(c.AgentID, false)
}

func (s *Service) slow(id string, on bool) (cpuguard.State, error) {
	sl, g := s.d.Slower(), s.d.Guard()
	if sl == nil || g == nil {
		return cpuguard.State{}, apperrors.Refuse(404, "this service doesn't slow agents")
	}
	do := sl.FullSpeed
	if on {
		do = sl.SlowNow
	}
	switch err := do(id); {
	case errors.Is(err, cpuguard.ErrCantSlow):
		return cpuguard.State{}, apperrors.Refuse(501, err.Error())
	case errors.Is(err, cpuguard.ErrNotBusy), errors.Is(err, cpuguard.ErrNoTerminal), errors.Is(err, cpuguard.ErrNotSlowed):
		return cpuguard.State{}, apperrors.Refuse(409, err.Error())
	case err != nil:
		return cpuguard.State{}, err
	}
	st, _ := g.State()
	return st, nil
}
