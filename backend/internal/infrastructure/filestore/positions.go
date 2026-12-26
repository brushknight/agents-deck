package filestore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

// OpenPositions reads positions.json at path into a map that saves every
// change back to it (atomically, mode 0600). When it doesn't exist yet, the
// "Desk" view of the older map-views.json at legacy (if any) comes in once
// (agentmap's ImportViews); legacy is read, never changed. A broken
// positions.json is set aside as positions.json.bad-<unix time> and the map
// starts again; so is one that can't be read.
//
// A path "" is a map in memory only (a demo), and legacy is not read.
func OpenPositions(path, legacy string) (*agentmap.Positions, error) {
	if path == "" {
		return agentmap.New(nil), nil
	}
	p := agentmap.New(func(data []byte) error {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return Write(path, data)
	})
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, importViews(p, legacy)
	}
	if err != nil { // there, but can't be read: kept, so the next save can't replace it
		bad := SetAside(path, err)
		if bad.Aside == "" {
			return p, fmt.Errorf("%s: can't be read, and it can't be set aside: %v", path, bad.Err)
		}
		return p, fmt.Errorf("%s: can't be read (%v); kept as %s, the map starts again", path, err, bad.Aside)
	}
	if err := p.Restore(b); err != nil {
		bad := SetAside(path, agentmap.ErrNotPositions)
		if bad.Aside == "" {
			return p, fmt.Errorf("%s: not a positions file, and it can't be set aside: %v", path, bad.Err)
		}
		return p, fmt.Errorf("%s: not a positions file (version %d); kept as %s, the map starts again", path, agentmap.Version, bad.Aside)
	}
	return p, nil
}

// importViews brings in map-views.json at legacy, if there is one.
func importViews(p *agentmap.Positions, legacy string) error {
	if legacy == "" {
		return nil
	}
	b, err := os.ReadFile(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.ImportViews(b, legacy)
}
