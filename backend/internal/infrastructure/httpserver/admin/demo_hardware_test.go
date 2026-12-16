package admin

import (
	"os"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/flash"
)

// serve --demo lists the made-up ports and flashes with the demo flasher:
// it never looks at the system's ports or opens one.
func TestDemoPortsAndFlasher(t *testing.T) {
	a := &Admin{Version: "0.1.0"}
	if err := UseDemo(a); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(a.DataDir) })
	ports, err := a.ListPorts()
	if err != nil || len(ports) != 3 || ports[0].Path != "/dev/cu.demo-new" {
		t.Fatalf("ports: %+v %v", ports, err)
	}
	if _, ok := a.Flasher.(flash.Demo); !ok {
		t.Fatalf("flasher: %T", a.Flasher)
	}
}
