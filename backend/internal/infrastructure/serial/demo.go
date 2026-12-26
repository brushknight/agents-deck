package serial

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"

// DemoList is the port listing of serve --demo: three made-up boards on USB.
// It never looks at the system.
func DemoList() ([]serialports.Info, error) {
	return []serialports.Info{
		{Path: "/dev/cu.demo-new", VID: "303a", PID: "1001", Product: "USB JTAG/serial debug unit", Likely: "esp32-usb"},
		{Path: "/dev/cu.demo-strip", VID: "1a86", PID: "55d3", Product: "USB Single Serial", Likely: "ch340"},
		{Path: "/dev/cu.demo-tall", VID: "303a", PID: "1001", Product: "USB JTAG/serial debug unit", Likely: "esp32-usb"},
	}, nil
}

var _ serialports.List = DemoList
