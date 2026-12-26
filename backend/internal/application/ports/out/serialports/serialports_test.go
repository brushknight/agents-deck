package serialports

import "testing"

func TestLikelyName(t *testing.T) {
	for likely, want := range map[string]string{
		"esp32-usb": "ESP32 native USB",
		"ch340":     "CH340/CH9102 USB serial",
		"cp210x":    "CP210x USB serial",
		"ftdi":      "FTDI USB serial",
		"":          "",
		"other":     "",
	} {
		if got := LikelyName(likely); got != want {
			t.Errorf("LikelyName(%q) = %q, want %q", likely, got, want)
		}
	}
}
