package serial

import (
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	"reflect"
	"testing"
)

func TestDemoList(t *testing.T) {
	got, err := DemoList()
	want := []serialports.Info{
		{Path: "/dev/cu.demo-new", VID: "303a", PID: "1001", Product: "USB JTAG/serial debug unit", Likely: "esp32-usb"},
		{Path: "/dev/cu.demo-strip", VID: "1a86", PID: "55d3", Product: "USB Single Serial", Likely: "ch340"},
		{Path: "/dev/cu.demo-tall", VID: "303a", PID: "1001", Product: "USB JTAG/serial debug unit", Likely: "esp32-usb"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestLikelyNameIsThePorts(t *testing.T) {
	if got := serialports.LikelyName("esp32-usb"); got != "ESP32 native USB" {
		t.Fatalf("%q", got)
	}
}
