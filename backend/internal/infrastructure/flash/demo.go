package flash

import (
	"context"
	"io"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
)

// Demo is the flasher of serve --demo. It pretends: a probe finds an ESP32-S3
// with 16 MB, a write takes about fifteen seconds. It never opens a port.
type Demo struct{}

var _ flasher.Flasher = (*Demo)(nil)

func (Demo) Probe(ctx context.Context, port serialports.Info) (flasher.Chip, error) {
	select {
	case <-ctx.Done():
		return flasher.Chip{}, ctx.Err()
	case <-time.After(1500 * time.Millisecond):
	}
	return flasher.Chip{Name: "ESP32-S3", MAC: "02:00:00:00:00:01", FlashSize: 16 << 20}, nil
}

func (Demo) Write(ctx context.Context, port serialports.Info, image io.Reader, size int64, offset uint32, prog flasher.Progress) error {
	step := func(d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
	prog("connect", 0, 0)
	if err := step(1500 * time.Millisecond); err != nil {
		return err
	}
	prog("erase", 0, size)
	if err := step(1500 * time.Millisecond); err != nil {
		return err
	}
	for done := int64(0); done < size; done += size / 40 {
		prog("write", done, size)
		if err := step(250 * time.Millisecond); err != nil {
			return err
		}
	}
	prog("write", size, size)
	prog("verify", 0, size)
	if err := step(time.Second); err != nil {
		return err
	}
	prog("verify", size, size)
	prog("reset", 0, 0)
	return step(500 * time.Millisecond)
}
