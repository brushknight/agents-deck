package flash

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/serial"
)

// SerialFlasher opens the port it is given and passes on its USB ids (they
// pick the reset: this simulated S3 on its own USB only enters download
// mode the USB way) and the offset.
func TestSerialFlasherPassesPortAndOffset(t *testing.T) {
	var opened []string
	old := openSerial
	t.Cleanup(func() { openSerial = old })
	var b *fakeBoard
	openSerial = func(path string, baud int) (serial.Port, error) {
		opened = append(opened, path)
		b = newFakeBoard()
		b.usbJTAG = true
		b.regs[uartDevBufNo] = uartNoUSBJTAG
		return b, nil
	}
	port := serialports.Info{Path: "/dev/cu.test-s3", VID: "303a", PID: "1001"}
	chip, err := SerialFlasher{}.Probe(context.Background(), port)
	if err != nil || chip.Name != "ESP32-S3" {
		t.Fatalf("probe: %+v %v", chip, err)
	}
	// With the ids, the USB reset is the only one tried: one boot into
	// download mode and one back into the firmware. A classic reset first
	// would boot the board once more.
	b.mu.Lock()
	resets := b.resets
	b.mu.Unlock()
	if resets != 2 {
		t.Errorf("the board was reset %d times, want 2: the USB ids didn't pick the USB reset", resets)
	}
	img := image(5000, 3)
	if err := (SerialFlasher{}).Write(context.Background(), port, bytes.NewReader(img), int64(len(img)), 0x10000, nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.flash[0x10000:0x10000+len(img)], img) {
		t.Error("the image isn't at the offset")
	}
	if bytes.Contains(b.ops, []byte{opChangeBaud}) {
		t.Error("changed the baud rate over native USB: the USB ids didn't arrive")
	}
	if len(opened) != 2 || opened[0] != port.Path || opened[1] != port.Path {
		t.Errorf("opened %v", opened)
	}
}

func TestSerialFlasherPortThatWontOpen(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-port")
	_, err := SerialFlasher{}.Probe(context.Background(), serialports.Info{Path: missing})
	if err == nil || !strings.Contains(err.Error(), "couldn't open "+missing) {
		t.Fatalf("probe: %v", err)
	}
	err = SerialFlasher{}.Write(context.Background(), serialports.Info{Path: missing}, bytes.NewReader([]byte{1}), 1, 0, nil)
	if err == nil || !strings.Contains(err.Error(), "couldn't open "+missing) {
		t.Fatalf("write: %v", err)
	}
}
