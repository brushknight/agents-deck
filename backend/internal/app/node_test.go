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
