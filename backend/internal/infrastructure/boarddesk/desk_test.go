package boarddesk

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// A borrow lends the port for what it asks, 30 minutes at most: asking for
// a day, or for nothing, still gives it back to Deck Link after 30 minutes.
func TestBorrowCappedAt30Minutes(t *testing.T) {
	for seconds, want := range map[int]time.Duration{
		5: 5 * time.Second, 1800: 30 * time.Minute, 1801: 30 * time.Minute, 99999: 30 * time.Minute,
		0: 30 * time.Minute, -3: 30 * time.Minute,
	} {
		if got := borrowFor(seconds); got != want {
			t.Errorf("borrow for %d seconds lends it for %v, want %v", seconds, got, want)
		}
	}
}

// The serial ports registered in config.json come through the file's
// owner: while the file is broken there are none, even ones that parse.
func TestRegisteredPortsNotHalfRead(t *testing.T) {
	dir := t.TempDir()
	h := testHost{config: filepath.Join(dir, "config.json"), parts: Parts{DataDir: dir}}
	body := `{"link": {"ports": [{"path": "/dev/cu.usbmodem-test1", "baud": 115200}]}, "deviceAddr": 7341}`
	if err := os.WriteFile(h.config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New(h)
	if len(a.registeredPorts()) != 1 {
		t.Fatalf("the test file gives %v", a.registeredPorts())
	}
	configfile.At(h.config).MarkBroken(errors.New("deviceAddr: not a string"))
	if ps := a.registeredPorts(); len(ps) != 0 {
		t.Errorf("a broken file: ports %v", ps)
	}
	if a.registered("/dev/cu.usbmodem-test1") {
		t.Error("a broken file: the port counts as registered")
	}
}
