// Package firmware is the service behind board firmware on this computer:
// the release catalogue in hand, and the jobs that flash a board over USB
// or update one over Wi-Fi, with their progress and their cancel.
//
// The management API (internal/admin) makes the checks on the boards, the
// ports and the files picked for them (Deck Link's state, the port book),
// then hands this service the Plan to run.
package firmware

import (
	"context"
	"io"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
)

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

// Service runs the firmware jobs.
type Service struct {
	jobs      *Jobs
	catalogue *Catalogue
	hw        Hardware
}

// NewService runs jobs in jobs, reads releases through catalogue and
// reaches the boards through hw.
func NewService(jobs *Jobs, catalogue *Catalogue, hw Hardware) *Service {
	return &Service{jobs: jobs, catalogue: catalogue, hw: hw}
}
