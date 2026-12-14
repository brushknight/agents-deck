package admin

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// The serial ports registered in config.json come through the file's
// owner: while the file is broken there are none, even ones that parse.
func TestRegisteredPortsNotHalfRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"link": {"ports": [{"path": "/dev/cu.usbmodem-test1", "baud": 115200}]}, "deviceAddr": 7341}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &Admin{Config: path}
	if len(a.registeredPorts()) != 1 {
		t.Fatalf("the test file gives %v", a.registeredPorts())
	}
	configfile.At(path).MarkBroken(errors.New("deviceAddr: not a string"))
	if ps := a.registeredPorts(); len(ps) != 0 {
		t.Errorf("a broken file: ports %v", ps)
	}
	if a.registered("/dev/cu.usbmodem-test1") {
		t.Error("a broken file: the port counts as registered")
	}
}
