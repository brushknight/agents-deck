package admin

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
)

// Board firmware is the firmware service's (services/firmware): the
// release catalogue in hand and the jobs. The handlers here make the checks
// on boards, ports and picked files, then start the job they planned.

// catalogue is the release catalogue in hand. It reads Firmware each time,
// so a test (or the demo) can swap it.
func (a *Admin) catalogue() *fwsvc.Catalogue {
	a.fwOnce.Do(a.makeFirmware)
	return a.cat
}

// firmware is the firmware service.
func (a *Admin) firmware() *fwsvc.Service {
	a.fwOnce.Do(a.makeFirmware)
	return a.fw
}

func (a *Admin) makeFirmware() {
	a.cat = fwsvc.NewCatalogue(func() fwsvc.Releases {
		if a.Firmware == nil {
			return nil
		}
		return a.Firmware
	}, time.Now, a.background)
	a.fw = fwsvc.NewService(a.jobs.book(), a.cat, fwHardware{a})
}

// flashPlan is a flash of image over USB on port at offset, as a job.
func flashPlan(port serialports.Info, base Job, offset uint32, image fwsvc.Image) fwsvc.Plan {
	base.Port = portID(port.Path)
	return fwsvc.Plan{Job: base, Flash: &fwsvc.Flash{Port: port, Offset: offset, Image: image}}
}

// otaPlan offers a board on Wi-Fi a version as a job, saying steps first.
func otaPlan(base Job, device, board, version string, steps ...string) fwsvc.Plan {
	return fwsvc.Plan{Job: base, OTA: &fwsvc.OTA{Device: device, Board: board, Version: version, Steps: steps}}
}

// fwHardware is what a firmware job reaches through this API
// (fwsvc.Hardware): the flasher, the ports it holds, the image files and
// the boards on Wi-Fi.
type fwHardware struct{ a *Admin }

var _ fwsvc.Hardware = fwHardware{}

func (h fwHardware) Flasher() flasher.Flasher                    { return h.a.Flasher }
func (h fwHardware) Hold(ctx context.Context, path string) error { return h.a.release(ctx, path) }
func (h fwHardware) HandBack(path string)                        { h.a.handBack(path) }

func (h fwHardware) Size(path string) (int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func (h fwHardware) Open(path string) (io.ReadCloser, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

func (h fwHardware) FollowOTA(ctx context.Context, up fwsvc.Progress, device, board, version string) error {
	return h.a.runOTA(ctx, up, device, board, version)
}
