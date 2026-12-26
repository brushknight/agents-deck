package app

import (
	"fmt"
	"strings"
	"testing"
)

// This machine keeps starting when its own name is kept for the deck, and
// says so in the log; a name that isn't a name at all stops the start.
func TestCheckMachineName(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
		log  string
	}{
		{"studio", true, ""},
		{"web", true, `this machine: "web" is a name kept for the deck itself: it still works, but pair or join it again under another name (machineName in config.json)`},
		{"Bad Name", false, ""},
	} {
		var logged []string
		err := checkMachineName(c.name, func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) })
		if (err == nil) != c.ok {
			t.Errorf("%q: %v", c.name, err)
		}
		if got := strings.Join(logged, "\n"); got != c.log {
			t.Errorf("%q logged %q, want %q", c.name, got, c.log)
		}
	}
}

// A listener on one address announces that address; one on every address
// announces each LAN address, read again each time, and the .local name.
func TestAnnounceAddrs(t *testing.T) {
	ips := []string{"192.0.2.10"}
	lan := func() []string { return ips }
	if got := announceAddrs("192.0.2.5:7341", "studio.local", lan)(); strings.Join(got, ",") != "192.0.2.5:7341" {
		t.Errorf("one address: %v", got)
	}
	all := announceAddrs("0.0.0.0:7341", "studio.local", lan)
	if got := strings.Join(all(), ","); got != "192.0.2.10:7341,studio.local:7341" {
		t.Errorf("every address: %s", got)
	}
	ips = []string{"192.0.2.10", "192.0.2.77"} // a VPN came up
	if got := strings.Join(all(), ","); got != "192.0.2.10:7341,192.0.2.77:7341,studio.local:7341" {
		t.Errorf("after a change: %s", got)
	}
	if got := announceAddrs(":7341", "studio", nil)(); len(got) != 0 {
		t.Errorf("no LAN address, no .local name: %v", got)
	}
	if announceAddrs("not an address", "studio.local", lan) != nil {
		t.Error("a bad deviceAddr announces something")
	}
}
