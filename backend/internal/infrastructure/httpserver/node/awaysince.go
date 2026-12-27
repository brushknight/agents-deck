package node

// Since when a machine is out of reach, kept on disk (away/<machine>, its
// time in RFC 3339), so a restart of this deck doesn't reset it to the
// restart: the away words ("out of reach since 14:02") and machines.ask
// keep the real time. Written once per absence, removed when the machine
// is reachable again.

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
)

func (m *Manager) awaySincePath(name string) string { return filepath.Join(m.Dir, "away", name) }

// savedAwaySince is the time kept for name, or def when none is.
func (m *Manager) savedAwaySince(name string, def time.Time) time.Time {
	if m.Dir == "" {
		return def
	}
	b, err := os.ReadFile(m.awaySincePath(name))
	if err != nil {
		return def
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil || t.After(def) {
		return def
	}
	return t
}

func (m *Manager) saveAwaySince(name string, t time.Time) {
	if m.Dir == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.awaySincePath(name)), 0o700)
	_ = filestore.Write(m.awaySincePath(name), []byte(t.UTC().Format(time.RFC3339)))
}

func (m *Manager) clearAwaySince(name string) {
	if m.Dir != "" {
		_ = os.Remove(m.awaySincePath(name))
	}
}
