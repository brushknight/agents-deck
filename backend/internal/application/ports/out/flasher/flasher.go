// Package flasher is the port for writing firmware to a board on a USB serial
// port, through its ROM bootloader. The adapter is internal/infrastructure/flash
// (flash.SerialFlasher); demo mode uses flash.Demo, tests their own fakes.
package flasher

import (
	"context"
	"errors"
	"io"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
)

// Flasher talks to a board's ROM bootloader on a serial port it opens itself.
type Flasher interface {
	// Probe enters the bootloader, reads the chip, and resets the board into
	// its firmware again.
	Probe(ctx context.Context, port serialports.Info) (Chip, error)
	// Write puts image (size bytes) into flash at offset, verifies it, and
	// resets the board into it.
	Write(ctx context.Context, port serialports.Info, image io.Reader, size int64, offset uint32, prog Progress) error
}

// Chip is what Probe found.
type Chip struct {
	Name      string // "ESP32-S3"
	MAC       string // aa:bb:cc:dd:ee:ff, from eFuse
	FlashSize int64  // bytes, from the flash's JEDEC id; 0 when it couldn't be read
}

// Progress reports a stage ("connect", "erase", "write", "verify", "reset")
// and how far it is, in bytes of the image (0, 0 when it has no size).
type Progress func(stage string, done, total int64)

// ErrNoBootloader: the board never answered in its download mode. The
// management API turns it into the "hold BOOT" help.
var ErrNoBootloader = errors.New("the board didn't answer in download mode: hold BOOT, press and release RST, let go of BOOT, then try again")
