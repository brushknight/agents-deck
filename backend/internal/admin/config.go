package admin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/link"
)

// config.json is shared with the rest of the service, hats, accounts and
// the CLI: every edit goes through its one owner (configfile), which reads
// the whole file and writes it back with only the edit's keys changed.

func (a *Admin) readConfig() map[string]any { return configfile.At(a.Config).Read() }

// editConfig changes config.json under its one lock, keeping every other
// key: fn decides on what the file holds now. While the deck runs closed on
// a broken file, nothing writes over it (configfile refuses too).
func (a *Admin) editConfig(fn func(cfg map[string]any) error) error {
	if a.ConfigProblem != "" {
		return errors.New(a.ConfigProblem)
	}
	return configfile.At(a.Config).Edit(fn)
}

func str(cfg map[string]any, key, def string) string {
	if v, ok := cfg[key].(string); ok {
		return v
	}
	return def
}

func boolean(cfg map[string]any, key string, def bool) bool {
	if v, ok := cfg[key].(bool); ok {
		return v
	}
	return def
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// registeredPorts is config.json "link.ports" (agentctl link add).
func (a *Admin) registeredPorts() []link.PortConfig {
	return a.registeredPortsFrom(a.readConfig()) // none while config.json is broken
}

// setRegisteredPorts rewrites config.json "link.ports" with fn's answer.
func (a *Admin) setRegisteredPorts(fn func([]link.PortConfig) []link.PortConfig) error {
	return a.editConfig(func(cfg map[string]any) error {
		ports := fn(a.registeredPortsFrom(cfg))
		l, _ := cfg["link"].(map[string]any)
		if l == nil {
			l = map[string]any{}
		}
		l["ports"] = ports
		cfg["link"] = l
		return nil
	})
}

func (a *Admin) registeredPortsFrom(cfg map[string]any) []link.PortConfig {
	var out []link.PortConfig
	l, _ := cfg["link"].(map[string]any)
	if l == nil {
		return out
	}
	b, _ := json.Marshal(l["ports"])
	_ = json.Unmarshal(b, &out)
	return out
}

// ---- names shown for devices ---------------------------------------------------

// labelBook keeps the names you give devices in Settings (rename), in
// device-names.json next to devices.json. A device keeps its id (what
// agentctl devices, the audit log and its certificate use); the name is
// only what Settings and agentctl show.
type labelBook struct {
	mu sync.Mutex
}

func (a *Admin) labelsPath() string { return filepath.Join(a.DataDir, "device-names.json") }

func (a *Admin) Labels() map[string]string {
	a.labels.mu.Lock()
	defer a.labels.mu.Unlock()
	out := map[string]string{}
	_ = filestore.ReadJSON(a.labelsPath(), &out) // none yet, or set aside (filestore logs it)
	if out == nil {
		out = map[string]string{} // the file held null
	}
	return out
}

func (a *Admin) setLabel(id, name string) error {
	a.labels.mu.Lock()
	defer a.labels.mu.Unlock()
	m := map[string]string{}
	_ = filestore.ReadJSON(a.labelsPath(), &m)
	if m == nil {
		m = map[string]string{} // the file held null
	}
	if name == "" || name == id {
		delete(m, id)
	} else {
		m[id] = name
	}
	if err := os.MkdirAll(a.DataDir, 0o700); err != nil {
		return err
	}
	return filestore.WriteJSON(a.labelsPath(), m)
}
