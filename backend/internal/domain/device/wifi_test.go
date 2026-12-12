package device

import (
	"strings"
	"testing"
)

func TestCheckWifi(t *testing.T) {
	for _, c := range []struct {
		ssid, password string
		ok             bool
	}{
		{"home", "", true},
		{"home", "12345678", true},
		{"home", strings.Repeat("p", 63), true},
		{"home", strings.Repeat("aF0", 21) + "a", true}, // 64 hex digits
		{"home", strings.Repeat("g", 64), false},
		{"home", "1234567", false},
		{"", "12345678", false},
		{strings.Repeat("n", 32), "", true},
		{strings.Repeat("n", 33), "", false},
	} {
		if err := CheckWifi(c.ssid, c.password); (err == nil) != c.ok {
			t.Errorf("%q %q: %v", c.ssid, c.password, err)
		}
	}
}

func TestCheckWifi_Sentences(t *testing.T) {
	if err := CheckWifi("", ""); err == nil || err.Error() != "the network name (SSID) must be 1 to 32 bytes" {
		t.Errorf("ssid: %v", err)
	}
	if err := CheckWifi("home", "short"); err == nil || err.Error() != "a Wi-Fi password has 8 to 63 characters (or 64 hex digits); leave it empty for an open network" {
		t.Errorf("password: %v", err)
	}
}
