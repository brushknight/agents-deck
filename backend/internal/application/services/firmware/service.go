// Package firmware is the service behind board firmware on this computer:
// the release catalogue, the jobs that flash a board over USB or update one
// over Wi-Fi (their progress and their cancel), and the commands that start
// them. Every command works on this computer only: the bus refuses it from
// the network, and the management API that sends it is never on the
// network listener.
//
// The checks that read the boards, the ports and the files picked for them
// (Deck Link's state, the port book) stay with the management API, behind
// Desk, until M04 leaves it handlers only; this service runs what they
// allow.
package firmware

import (
	"context"
	"io"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardinstall"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/jobcancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portflash"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portinstall"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
)

// Desk is the management API's part of each command: the checks on the
// board, the port and the file, in the order it has always made them. A
// job command answers the Plan to start; the others answer what the API
// writes back. A check that fails answers a *Refusal.
type Desk interface {
	PortFlash(ctx context.Context, c portflash.PortFlashCommand) (Plan, error)
	BoardUpdate(ctx context.Context, c boardupdate.BoardUpdateCommand) (Plan, error)
	BoardInstall(ctx context.Context, c boardinstall.BoardInstallCommand) (Plan, error)
	PortInstall(ctx context.Context, c portinstall.PortInstallCommand) (Plan, error)
	BoardFile(ctx context.Context, c boardfile.BoardFileCommand) (any, error)
	PortFile(ctx context.Context, c portfile.PortFileCommand) (any, error)
	BuildAdd(ctx context.Context, c buildadd.BuildAddCommand) (any, error)
	BuildRemove(ctx context.Context, c buildremove.BuildRemoveCommand) ([]string, error)
}

// Hardware is what a running job reaches: the flasher, the USB port it
// takes from Deck Link while it writes, the image files, and a board on
// Wi-Fi it offers a version to.
type Hardware interface {
	Flasher() flasher.Flasher
	// Hold takes the port at path from Deck Link and waits until Deck Link
	// has let go of it; HandBack returns it.
	Hold(ctx context.Context, path string) error
	HandBack(path string)
	// Size is an image file's size; Open opens one to write, with its size.
	Size(path string) (int64, error)
	Open(path string) (io.ReadCloser, int64, error)
	// FollowOTA offers a board on Wi-Fi the version and reports its
	// progress through up until it is done, failed or refused.
	FollowOTA(ctx context.Context, up Progress, device, board, version string) error
}

// Refusal is a command the checks turned down, before anything ran: the
// status the management API answers (an HTTP status, as the audit log
// keeps them) and why. WithJob: the answer names the job in the way.
type Refusal struct {
	Status  int
	Reason  string
	Job     string
	WithJob bool
}

func (r *Refusal) Error() string { return r.Reason }

// Refuse is a refusal with its status and reason.
func Refuse(status int, reason string) error { return &Refusal{Status: status, Reason: reason} }

// InTheWay is a refusal that names the job in the way.
func InTheWay(status int, reason, job string) error {
	return &Refusal{Status: status, Reason: reason, Job: job, WithJob: true}
}

// Service runs the firmware commands and keeps their jobs.
type Service struct {
	jobs      *Jobs
	catalogue *Catalogue
	desk      Desk
	hw        Hardware
}

// NewService runs jobs in jobs, reads releases through catalogue, checks
// through desk and reaches the boards through hw.
func NewService(jobs *Jobs, catalogue *Catalogue, desk Desk, hw Hardware) *Service {
	return &Service{jobs: jobs, catalogue: catalogue, desk: desk, hw: hw}
}

// Register puts every firmware command on b.
func Register(b *bus.Bus, s *Service) {
	bus.Register(b, s.PortFlash)
	bus.Register(b, s.BoardUpdate)
	bus.Register(b, s.BoardInstall)
	bus.Register(b, s.PortInstall)
	bus.Register(b, s.BoardFile)
	bus.Register(b, s.PortFile)
	bus.Register(b, s.BuildAdd)
	bus.Register(b, s.BuildRemove)
	bus.Register(b, s.Cancel)
}

// PortFlash writes a release's firmware, or a build made here, to the
// board on a USB port.
func (s *Service) PortFlash(ctx context.Context, c portflash.PortFlashCommand) (Job, error) {
	return s.start(s.desk.PortFlash(ctx, c))
}

// BoardUpdate updates a board over its USB cable or over Wi-Fi.
func (s *Service) BoardUpdate(ctx context.Context, c boardupdate.BoardUpdateCommand) (Job, error) {
	return s.start(s.desk.BoardUpdate(ctx, c))
}

// BoardInstall installs a file picked for a board.
func (s *Service) BoardInstall(ctx context.Context, c boardinstall.BoardInstallCommand) (Job, error) {
	return s.start(s.desk.BoardInstall(ctx, c))
}

// PortInstall writes a file picked for the board on a port.
func (s *Service) PortInstall(ctx context.Context, c portinstall.PortInstallCommand) (Job, error) {
	return s.start(s.desk.PortInstall(ctx, c))
}

// BoardFile keeps a file picked for a board, after its checks.
func (s *Service) BoardFile(ctx context.Context, c boardfile.BoardFileCommand) (any, error) {
	return s.desk.BoardFile(ctx, c)
}

// PortFile keeps a file picked for the board on a port, after its checks.
func (s *Service) PortFile(ctx context.Context, c portfile.PortFileCommand) (any, error) {
	return s.desk.PortFile(ctx, c)
}

// BuildAdd files a build made on this computer.
func (s *Service) BuildAdd(ctx context.Context, c buildadd.BuildAddCommand) (any, error) {
	return s.desk.BuildAdd(ctx, c)
}

// BuildRemove removes builds made on this computer; it answers the
// versions it removed.
func (s *Service) BuildRemove(ctx context.Context, c buildremove.BuildRemoveCommand) ([]string, error) {
	return s.desk.BuildRemove(ctx, c)
}

// Cancel stops a running job. Its work sees its context end and stops; the
// job ends cancelled.
func (s *Service) Cancel(_ context.Context, c jobcancel.JobCancelCommand) (struct{}, error) {
	if !s.jobs.Cancel(c.Job) {
		return struct{}{}, Refuse(409, "that job isn't running")
	}
	return struct{}{}, nil
}

// start starts the job a plan says, or passes on the refusal.
func (s *Service) start(p Plan, err error) (Job, error) {
	if err != nil {
		return Job{}, err
	}
	return s.Start(p), nil
}
