package boarddesk

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	devicesvc "github.com/brushknight/agents-deck/backend/internal/application/services/device"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// Made-up boards: an ESP32 on its own USB (its MAC as the serial) and an
// adapter with no serial number.
const (
	fakeMAC = "02:00:00:AA:BB:01"
	fakeKey = "303a:1001:" + fakeMAC
)

func followRig(t *testing.T, ports []boardlink.PortConfig, listed *[]serialports.Info) *Desk {
	t.Helper()
	old := followEvery
	followEvery = 0
	t.Cleanup(func() { followEvery = old })
	dir := t.TempDir()
	h := testHost{config: filepath.Join(dir, "config.json"), parts: Parts{DataDir: dir,
		ListPorts: func() ([]serialports.Info, error) { return *listed, nil }}}
	b, _ := json.Marshal(map[string]any{"link": map[string]any{"ports": ports}, "keep": "me"})
	if err := os.WriteFile(h.config, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return New(h)
}

// testHost is a management API with a config.json and no catalogue, jobs
// or device service of its own.
type testHost struct {
	config string
	parts  Parts
}

func (h testHost) Parts() Parts               { return h.parts }
func (h testHost) ReadConfig() map[string]any { return configfile.At(h.config).Read() }
func (h testHost) EditConfig(fn func(cfg map[string]any) error) error {
	return configfile.At(h.config).Edit(fn)
}
func (h testHost) Catalogue() *fwsvc.Catalogue {
	return fwsvc.NewCatalogue(func() fwsvc.Releases { return nil }, time.Now, func(fn func()) { fn() })
}
func (h testHost) Jobs() *fwsvc.Jobs                 { return jobs }
func (h testHost) ReleaseKey() bool                  { return false }
func (h testHost) DeviceService() *devicesvc.Service { return nil }

var jobs = fwsvc.NewJobs(time.Now)

func TestFollowPortsMovesARegisteredBoard(t *testing.T) {
	listed := []serialports.Info{{Path: "/dev/cu.usbmodem111401", VID: "303a", PID: "1001", Serial: fakeMAC, Likely: "esp32-usb"}}
	a := followRig(t, []boardlink.PortConfig{{Path: "/dev/cu.usbmodem11401", Baud: 115200, USB: fakeKey}}, &listed)

	got := a.LinkPorts(a.registeredPorts())
	if len(got) != 1 || got[0].Path != "/dev/cu.usbmodem111401" || got[0].USB != fakeKey || got[0].Baud != 115200 {
		t.Fatalf("not followed: %+v", got)
	}
	if reg := a.registeredPorts(); len(reg) != 1 || reg[0].Path != "/dev/cu.usbmodem111401" {
		t.Fatalf("config.json not updated: %+v", reg)
	}
	if cfg := a.readConfig(); cfg["keep"] != "me" {
		t.Errorf("other settings lost: %v", cfg)
	}
	// The ports list shows it registered on its new path, not as a new board.
	for _, r := range a.portRows() {
		if r.Path == "/dev/cu.usbmodem111401" && (!r.Registered || r.State == PortNew) {
			t.Errorf("new path not registered: %+v", r)
		}
		if r.Path == "/dev/cu.usbmodem11401" {
			t.Errorf("old path still listed: %+v", r)
		}
	}
}

func TestFollowPortsLearnsOldRegistrations(t *testing.T) {
	listed := []serialports.Info{
		{Path: "/dev/cu.usbmodem1101", VID: "303a", PID: "1001", Serial: fakeMAC},
		{Path: "/dev/cu.usbserial-10", VID: "1a86", PID: "7523"}, // no serial number
	}
	a := followRig(t, []boardlink.PortConfig{{Path: "/dev/cu.usbmodem1101"}, {Path: "/dev/cu.usbserial-10"}}, &listed)

	got := a.LinkPorts(a.registeredPorts())
	if len(got) != 2 || got[0].Path != "/dev/cu.usbmodem1101" || got[1].Path != "/dev/cu.usbserial-10" {
		t.Fatalf("paths changed: %+v", got)
	}
	reg := a.registeredPorts()
	if reg[0].USB != fakeKey || reg[1].USB != "" {
		t.Fatalf("identity not learned (or made up): %+v", reg)
	}
	// Then the board moves: it is followed by the identity it learned.
	listed = []serialports.Info{{Path: "/dev/cu.usbmodem2101", VID: "303a", PID: "1001", Serial: fakeMAC}}
	if got := a.LinkPorts(a.registeredPorts()); got[0].Path != "/dev/cu.usbmodem2101" || got[1].Path != "/dev/cu.usbserial-10" {
		t.Fatalf("after the move: %+v", got)
	}
}

func TestFollowPortsLeavesAmbiguousAndTakenPorts(t *testing.T) {
	cases := map[string]struct {
		ports  []boardlink.PortConfig
		listed []serialports.Info
	}{
		"two ports with the same identity": {
			[]boardlink.PortConfig{{Path: "/dev/cu.usbmodem11401", USB: fakeKey}},
			[]serialports.Info{{Path: "/dev/cu.usbmodem2101", VID: "303a", PID: "1001", Serial: fakeMAC},
				{Path: "/dev/cu.usbmodem3101", VID: "303a", PID: "1001", Serial: fakeMAC}},
		},
		"its new path is registered already": {
			[]boardlink.PortConfig{{Path: "/dev/cu.usbmodem11401", USB: fakeKey}, {Path: "/dev/cu.usbmodem2101"}},
			[]serialports.Info{{Path: "/dev/cu.usbmodem2101", VID: "303a", PID: "1001", Serial: fakeMAC}},
		},
		"not plugged in": {
			[]boardlink.PortConfig{{Path: "/dev/cu.usbmodem11401", USB: fakeKey}},
			[]serialports.Info{{Path: "/dev/cu.usbmodem2101", VID: "303a", PID: "1001", Serial: "02:00:00:AA:BB:99"}},
		},
	}
	for name, c := range cases {
		listed := c.listed
		a := followRig(t, c.ports, &listed)
		if got := a.LinkPorts(a.registeredPorts()); got[0].Path != "/dev/cu.usbmodem11401" {
			t.Errorf("%s: moved to %s", name, got[0].Path)
		}
	}
}
