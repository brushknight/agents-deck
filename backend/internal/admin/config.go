package admin

import (
	"errors"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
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
