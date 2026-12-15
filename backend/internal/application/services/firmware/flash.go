package firmware

import (
	"context"
	"errors"
	"fmt"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
)

// Plan is a job the checks allowed, ready to start: its first state, and
// either a flash over USB or an update over Wi-Fi.
type Plan struct {
	Job   Job
	Flash *Flash
	OTA   *OTA
}

// Flash writes an image to the board on a USB port at Offset.
type Flash struct {
	Port   serialports.Info
	Offset uint32
	Image  Image
}

// Image is what a flash writes: a file on this computer (Path, and what
// getting it took, in words), or a release's image (Board and Version),
// downloaded and checked against the release's signed checksums first.
type Image struct {
	Path           string
	Steps          []string
	Board, Version string
}

// OTA offers a board on Wi-Fi a version and follows it until it is done.
// Steps are said first, before the offer.
type OTA struct {
	Device, Board, Version string
	Steps                  []string
}

// connecting is a flash's first words, until the board answers.
const connecting = "Waiting for the board to answer in install mode"

// Start starts the job p plans.
func (s *Service) Start(p Plan) Job {
	if p.OTA != nil {
		o := *p.OTA
		return s.jobs.Start(p.Job, func(ctx context.Context, up Progress) error {
			if len(o.Steps) > 0 {
				up(func(j *Job) { j.Steps = append(j.Steps, o.Steps...) })
			}
			return s.hw.FollowOTA(ctx, up, o.Device, o.Board, o.Version)
		})
	}
	return s.flash(p.Job, *p.Flash)
}

// flash runs a flash of f's image as a job: it gets the image, takes the
// port from Deck Link, writes at f.Offset and hands the port back so the
// board pairs. The checks made sure nothing else writes to the port.
func (s *Service) flash(base Job, f Flash) Job {
	if base.Stage == "" {
		base.Stage, base.Message = "connect", connecting
	}
	return s.jobs.Start(base, func(ctx context.Context, up Progress) error {
		img, steps, err := s.image(ctx, f.Image)
		if err != nil {
			return err
		}
		file, size, err := s.hw.Open(img)
		if err != nil {
			return err
		}
		defer file.Close()
		up(func(j *Job) {
			j.Percent = 5
			j.Steps = append(j.Steps, steps...)
			j.Stage, j.Message = "connect", connecting
		})
		if err := s.hw.Hold(ctx, f.Port.Path); err != nil {
			return err
		}
		defer s.hw.HandBack(f.Port.Path)
		answered := false
		err = s.hw.Flasher().Write(ctx, f.Port, file, size, f.Offset, func(stage string, done, total int64) {
			up(func(j *Job) {
				if stage != "connect" && !answered {
					answered = true
					j.Steps = append(j.Steps, "Board answered in install mode")
				}
				j.Stage, j.Done, j.Total = stage, done, total
				j.Percent = flashPercent(stage, done, total)
				j.Message = map[string]string{
					"connect": connecting,
					"erase":   "Erasing",
					"write":   "Writing",
					"verify":  "Checking what was written",
					"reset":   "Restarting the board",
				}[stage]
				if stage == "reset" && !contains(j.Steps, "Verified what was written") {
					j.Steps = append(j.Steps, "Wrote the firmware", "Verified what was written")
				}
			})
		})
		if err != nil {
			up(func(j *Job) {
				j.BootHelp = errors.Is(err, flasher.ErrNoBootloader)
			})
			return errors.New(PlainError(err))
		}
		up(func(j *Job) {
			j.Stage, j.Message = "reset", "Done. The board restarts and pairs in a few seconds."
			if !contains(j.Steps, "Verified what was written") {
				j.Steps = append(j.Steps, "Wrote the firmware", "Verified what was written")
			}
			j.Steps = append(j.Steps, "Restarted the board")
		})
		return nil
	})
}

// image is the path of what a flash writes, and what getting it took in
// words: a release's image is downloaded and checked first.
func (s *Service) image(ctx context.Context, im Image) (string, []string, error) {
	if im.Path != "" {
		return im.Path, im.Steps, nil
	}
	src := s.catalogue.source()
	if src == nil {
		return "", nil, errors.New("this service has no firmware catalog")
	}
	img, err := src.Image(ctx, im.Board, im.Version)
	if err != nil {
		return "", nil, err
	}
	size, err := s.hw.Size(img)
	if err != nil {
		return "", nil, err
	}
	return img, []string{fmt.Sprintf("Downloaded firmware %s (%s)", im.Version, Megabytes(size)),
		"Checked its signature and checksum"}, nil
}

// PlainError says a flasher's error in words.
func PlainError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "the board took too long to answer: hold BOOT, press and release RST, let go of BOOT, then try again"
	case errors.Is(err, context.Canceled):
		return "stopped"
	}
	return err.Error()
}

// flashPercent spreads the flasher's stages over 5..100: writing is most of it.
func flashPercent(stage string, done, total int64) int {
	frac := 0.0
	if total > 0 {
		frac = float64(done) / float64(total)
	}
	switch stage {
	case "connect":
		return 5
	case "erase":
		return 8
	case "write":
		return 10 + int(frac*80)
	case "verify":
		return 90 + int(frac*7)
	case "reset":
		return 98
	}
	return 5
}

// Megabytes is a size in words ("1.5 MB").
func Megabytes(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}
