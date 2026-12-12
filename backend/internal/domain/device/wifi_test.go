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
