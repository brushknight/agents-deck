package admin

import (
	"context"
	"path"
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
)

// The boards desk's state, as the tests here look at it (the desk is
// infrastructure/boarddesk since M04b). They look from outside, the way the
// rest of the service sees it: config.json, and the ports Deck Link may open.
// Changes go through the routes, so nothing here gets past the bus.

// registeredPorts is config.json "link.ports" (none while the file is broken).
func (a *Admin) registeredPorts() []boardlink.PortConfig {
	var l struct {
		Ports []boardlink.PortConfig `json:"ports"`
	}
	configfile.Decode(a.readConfig(), "link", &l)
	return l.Ports
}

func (a *Admin) registered(p string) bool {
	for _, r := range a.registeredPorts() {
		if r.Path == p {
			return true
		}
	}
	return false
}

// ignored is config.json "ignoredPorts".
func (a *Admin) ignored() map[string]bool {
	var l []string
	configfile.Decode(a.readConfig(), "ignoredPorts", &l)
	out := map[string]bool{}
	for _, p := range l {
		out[p] = true
	}
	return out
}

// held: the service holds the registered port at p, so Deck Link may not
// open it (LinkPorts leaves it out).
func (a *Admin) held(p string) bool {
	ps := a.registeredPorts()
	if !a.registered(p) {
		return false
	}
	for _, l := range a.LinkPorts(ps) {
		if l.Path == p {
			return false
		}
	}
	return true
}

func (a *Admin) release(ctx context.Context, path string) error {
	return a.boards().Hardware().Hold(ctx, path)
}
func (a *Admin) setLabel(id, name string) error { return a.boards().SetLabel(id, name) }
func (a *Admin) labelsPath() string             { return filepath.Join(a.DataDir, "device-names.json") }

// portID is how a port is named in URLs: the last part of its path.
func portID(p string) string { return path.Base(p) }
