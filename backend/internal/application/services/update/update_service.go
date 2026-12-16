// Package update is the update service: the update page of Settings (what
// the updater knows, a check now, an install) and the daily check that runs
// as the update mode says. Its query and commands need admin and work on
// this computer only: the bus refuses them from the network, and the
// management API that sends them is never on the network listener.
//
// Checking, downloading and installing are ports/out/installer
// (internal/infrastructure/update); the rules on versions and installs are domain/update.
// An install runs as a job of the firmware service's job book, beside the
// boards' flashes and updates, so the dashboard follows it the same way.
package update

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/updateapply"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/updatecheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/updateget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/repository"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// JobKind is an install's job kind.
const JobKind = "app-update"

// Jobs is the job book an install runs in (fwsvc.Jobs).
type Jobs interface {
	// StartUnless starts a job unless a running one that match picks is
	// there (that one is the answer), in one step.
	StartUnless(match func(fwsvc.Job) bool, base fwsvc.Job, fn fwsvc.Run) (fwsvc.Job, bool)
	Running(match func(fwsvc.Job) bool) (fwsvc.Job, bool)
}

// Deps is what the service works with. Each one is read when it is used,
// so the management API can swap a part (the demo does).
type Deps struct {
	// Installer is the updater; nil: this service can't update itself.
	Installer func() installer.Installer
	// Current is this service's version and how it was installed, for
	// the state when there is no updater.
	Current func() (version, install string)
	// Config is config.json, which holds the update mode.
	Config repository.ConfigRepository
	Jobs   Jobs
	// ReleaseKey: this build can check what it downloads (and so install it).
	ReleaseKey func() bool
	// Catalogue reads the boards' firmware list of the latest release
	// again, with every check (nil: none here).
	Catalogue func(ctx context.Context)
	// Background runs fn after the command that started it.
	Background func(fn func())
	Now        func() time.Time
}

// Service runs the update query and commands, and the daily check.
type Service struct {
	d       Deps
	mu      sync.Mutex
	checked time.Time // when the deck last looked
}

// NewService is the update service over d.
func NewService(d Deps) *Service { return &Service{d: d} }

// Register puts the update query and commands on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.Get)
	bus.Register(b, s.Check)
	bus.Register(b, s.Apply)
}

// View is GET /admin/v1/update: the updater's state, the mode and when
// it last looked.
type View struct {
	installer.State
	Mode       string    `json:"mode"`
	Checked    time.Time `json:"checked,omitzero"`
	ReleaseKey bool      `json:"releaseKey"`
	Job        string    `json:"job,omitempty"` // an install that runs
}

// State is what the updater knows, without asking the network.
func (s *Service) State() installer.State {
	inst := s.d.Installer()
	if inst == nil {
		v, kind := s.d.Current()
		return installer.State{State: updaterule.StateDisabled, Current: v, Install: kind,
			Message: "This service can't update itself."}
	}
	return inst.State()
}

// Mode is the update mode config.json holds now.
func (s *Service) Mode() string { return updaterule.ModeOf(s.d.Config.Read()) }

func (s *Service) view() View {
	s.mu.Lock()
	checked := s.checked
	s.mu.Unlock()
	v := View{State: s.State(), Mode: s.Mode(), Checked: checked, ReleaseKey: s.d.ReleaseKey()}
	if j, ok := s.d.Jobs.Running(isInstall); ok {
		v.Job = j.ID
	}
	return v
}

func isInstall(j fwsvc.Job) bool { return j.Kind == JobKind }

func (s *Service) looked() {
	s.mu.Lock()
	s.checked = s.d.Now().UTC()
	s.mu.Unlock()
}

// Get is the update page.
func (s *Service) Get(context.Context, updateget.UpdateGetQuery) (View, error) { return s.view(), nil }

// Check looks for a new release now. It answers the page once the release
// is read; a download that follows runs on.
func (s *Service) Check(ctx context.Context, _ updatecheck.UpdateCheckCommand) (View, error) {
	inst := s.d.Installer()
	if inst == nil {
		return View{}, apperrors.Refuse(501, "this service can't update itself")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err := inst.Check(ctx)
	s.looked()
	if err != nil {
		return View{}, apperrors.Refuse(502, "couldn't reach the releases: "+err.Error())
	}
	s.d.Background(func() { // fetch it now, so Install doesn't wait
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := s.check(ctx, false); err != nil {
			log.Printf("update: %v", err)
		}
	})
	return s.view(), nil
}

// Apply downloads (if needed) and installs the latest release as a job;
// the service restarts at the end. An install that runs already is the
// answer. Nothing is installed unless the updater offers a release this
// copy installs itself.
func (s *Service) Apply(_ context.Context, _ updateapply.UpdateApplyCommand) (fwsvc.Job, error) {
	inst := s.d.Installer()
	if inst == nil {
		return fwsvc.Job{}, apperrors.Refuse(501, "this service can't update itself")
	}
	st := inst.State()
	switch {
	case st.State == updaterule.StateDisabled:
		msg := st.Message
		if msg == "" {
			msg = updaterule.ErrNoReleaseKey.Error()
		}
		return fwsvc.Job{}, apperrors.Refuse(409, msg)
	case updaterule.NotifyOnly(st.Install):
		return fwsvc.Job{}, apperrors.Refuse(409, st.Message)
	case st.State == updaterule.StateNone && st.Version != "":
		return fwsvc.Job{}, apperrors.Refuse(409, "agents deck is up to date")
	}
	// One step: installs asked at the same time make one job.
	j, _ := s.d.Jobs.StartUnless(isInstall, fwsvc.Job{Kind: JobKind, Version: st.Version, Message: "Downloading the update"},
		func(ctx context.Context, up func(func(*fwsvc.Job))) error {
			up(func(j *fwsvc.Job) { j.Stage, j.Percent = "download", 10 })
			inst := s.d.Installer()
			got, err := inst.Download(ctx)
			if err != nil {
				return err
			}
			up(func(j *fwsvc.Job) {
				j.Stage, j.Percent, j.Version = "install", 70, got.Version
				j.Message = "Installing " + got.Version + ". The service and the app restart in a moment; agents keep running."
				j.Steps = append(j.Steps, "Downloaded and checked "+got.Version)
			})
			log.Printf("update to %s asked from Settings: installing, the service restarts", got.Version)
			return inst.Apply(ctx)
		})
	return j, nil
}

// check looks for a new release; one that is out is downloaded and checked
// so it is ready to install, and with install it is installed.
func (s *Service) check(ctx context.Context, install bool) error {
	inst := s.d.Installer()
	if inst == nil {
		return errNoUpdater
	}
	st, err := inst.Check(ctx)
	s.looked()
	if s.d.Catalogue != nil {
		s.d.Catalogue(ctx)
	}
	if err != nil {
		return err
	}
	if st.State == updaterule.StateAvailable && !updaterule.NotifyOnly(st.Install) && st.Message == "" {
		if st, err = inst.Download(ctx); err != nil {
			return err
		}
	}
	if install && st.State == updaterule.StateReady {
		log.Printf("update: installing %s by itself (updates: auto)", st.Version)
		return inst.Apply(ctx)
	}
	return nil
}

// Run checks for updates first after start and then every every, as the
// update mode says ("off" never checks; "auto" installs what it finds),
// until ctx ends. first is 2 minutes and every a day when they are 0.
func (s *Service) Run(ctx context.Context, first, every time.Duration) {
	if first <= 0 {
		first = 2 * time.Minute
	}
	if every <= 0 {
		every = 24 * time.Hour
	}
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if mode := s.Mode(); mode != updaterule.ModeOff {
			cctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			if err := s.check(cctx, mode == updaterule.ModeAuto); err != nil {
				log.Printf("update check: %v", err)
			}
			cancel()
		}
		t.Reset(every)
	}
}

var errNoUpdater = errors.New("this service can't update itself")
