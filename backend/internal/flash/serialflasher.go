package flash

import (
	"context"
	"fmt"
	"io"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	"github.com/brushknight/agents-deck/backend/internal/serial"
)

// SerialFlasher is the real flasher.Flasher: it opens the port itself (only
// ever a registered one, after the Deck Link manager let go of it) and runs
// the Go flasher on it.
type SerialFlasher struct{}

var _ flasher.Flasher = SerialFlasher{}

func (SerialFlasher) Probe(ctx context.Context, port serialports.Info) (Chip, error) {
	p, err := serial.Open(port.Path, 115200)
	if err != nil {
		return Chip{}, fmt.Errorf("couldn't open %s: %w", port.Path, err)
	}
	defer p.Close()
	return ProbeWith(ctx, p, Options{VID: port.VID, PID: port.PID})
}

func (SerialFlasher) Write(ctx context.Context, port serialports.Info, image io.Reader, size int64, offset uint32, prog Progress) error {
	p, err := serial.Open(port.Path, 115200)
	if err != nil {
		return fmt.Errorf("couldn't open %s: %w", port.Path, err)
	}
	defer p.Close()
	return WriteWith(ctx, p, image, size, offset, prog, Options{VID: port.VID, PID: port.PID})
}
