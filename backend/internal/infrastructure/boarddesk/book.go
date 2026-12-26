package boarddesk

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

// The port book: config.json "link.ports" (agentctl link add) and
// "ignoredPorts", through the host's one owner of the file.

// registeredPorts is config.json "link.ports" (agentctl link add).
func (a *Desk) registeredPorts() []boardlink.PortConfig {
	return a.registeredPortsFrom(a.readConfig()) // none while config.json is broken
}

// setRegisteredPorts rewrites config.json "link.ports" with fn's answer.
func (a *Desk) setRegisteredPorts(fn func([]boardlink.PortConfig) []boardlink.PortConfig) error {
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

func (a *Desk) registeredPortsFrom(cfg map[string]any) []boardlink.PortConfig {
	var out []boardlink.PortConfig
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

func (a *Desk) labelsPath() string { return filepath.Join(a.p().DataDir, "device-names.json") }

// Labels are the names given to devices, by device id.
func (a *Desk) Labels() map[string]string {
	a.labels.mu.Lock()
	defer a.labels.mu.Unlock()
	out := map[string]string{}
	_ = filestore.ReadJSON(a.labelsPath(), &out) // none yet, or set aside (filestore logs it)
	if out == nil {
		out = map[string]string{} // the file held null
	}
	return out
}

// SetLabel names device id; "" or its id takes the name away.
func (a *Desk) SetLabel(id, name string) error { return a.setLabel(id, name) }

func (a *Desk) setLabel(id, name string) error {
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
	if err := os.MkdirAll(a.p().DataDir, 0o700); err != nil {
		return err
	}
	return filestore.WriteJSON(a.labelsPath(), m)
}
