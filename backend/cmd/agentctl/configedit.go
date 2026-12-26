package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/boardlink"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/local"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/configfile"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/daemon"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// editConfig makes one edit of config.json (agentctl set, link add and rm,
// account add, default and rm). While the service runs it makes it, as
// config.json's one writer; only when it is stopped does the CLI write the
// file itself. It answers the line to show.
func editConfig(e local.ConfigEdit) (string, error) {
	// A file this CLI reads as broken is never edited, even by a service
	// that started on it when it was good: the edit isn't sent.
	if cfg := loadConfig(); cfg.Broken != nil {
		return "", fmt.Errorf("config.json is broken (%v): fix %s first; nothing was changed", cfg.Broken, paths.Config())
	}
	var res struct{ Message string }
	err := call("POST", "/local/config", e, &res)
	var se *statusError
	if errors.Is(err, errNotRunning) || errors.As(err, &se) && se.code == http.StatusNotFound {
		// The service is stopped, or from before POST /local/config: write
		// the file here, as that version's CLI did. A broken file never gets
		// here (refused above, and by configfile itself). Any other refusal
		// is the service's answer.
		return applyConfigEdit(e)
	}
	return res.Message, err
}

// applyConfigEdit makes the edit through config.json's owner in this
// process (configfile): the service's POST /local/config, or the CLI while
// the service is stopped. Each edit decides on the file as it is now.
func applyConfigEdit(e local.ConfigEdit) (string, error) {
	file := configfile.At(paths.Config())
	switch e.Op {
	case "set":
		if err := daemon.CheckSetting(e.Key, e.Value); err != nil {
			return "", err
		}
		err := file.Edit(func(cfg map[string]any) error { cfg[e.Key] = e.Value; return nil })
		return fmt.Sprintf("%s = %s", e.Key, e.Value), err
	case "link-add", "link-rm":
		if e.Port == "" {
			return "", errors.New("no port")
		}
		var msg string
		err := file.Edit(func(cfg map[string]any) error {
			l, _ := cfg["link"].(map[string]any)
			if l == nil {
				l = map[string]any{}
			}
			var ports []boardlink.PortConfig
			configfile.Decode(l, "ports", &ports)
			var err error
			if e.Op == "link-add" {
				ports, msg = addPort(ports, e.Port, e.Baud)
			} else if ports, msg, err = removePort(ports, e.Port); err != nil {
				return err
			}
			l["ports"] = ports
			cfg["link"] = l
			return nil
		})
		return msg, err
	case "account-add", "account-default", "account-rm":
		return "", accounts.Edit(func(list []accounts.Account, def string) ([]accounts.Account, string, error) {
			return editAccounts(list, def, e)
		})
	}
	return "", fmt.Errorf("unknown config edit %q", e.Op)
}

func addPort(ports []boardlink.PortConfig, port string, baud int) ([]boardlink.PortConfig, string) {
	if baud <= 0 {
		baud = 115200
	}
	for i, p := range ports {
		if p.Path == port {
			ports[i].Baud = baud
			return ports, fmt.Sprintf("%s: baud %d", port, baud)
		}
	}
	return append(ports, boardlink.PortConfig{Path: port, Baud: baud}),
		fmt.Sprintf("%s registered: the daemon opens it within 2 seconds. A new board then waits for `agentctl devices approve <name>`.", port)
}

func removePort(ports []boardlink.PortConfig, port string) ([]boardlink.PortConfig, string, error) {
	out := ports[:0]
	found := false
	for _, p := range ports {
		if p.Path == port {
			found = true
			continue
		}
		out = append(out, p)
	}
	if !found {
		return nil, "", fmt.Errorf("%s isn't registered", port)
	}
	return out, fmt.Sprintf("%s removed: the daemon lets go of it within 2 seconds", port), nil
}

// defaultOf is the account new agents start in, as accounts.Default picks
// it from this list: def when it names one, else the one in Claude Code's
// default folder, else the first.
func defaultOf(list []accounts.Account, def string) string {
	if _, ok := find(list, def); ok {
		return def
	}
	for _, a := range list {
		if a.IsHome() {
			return a.Name
		}
	}
	if len(list) > 0 {
		return list[0].Name
	}
	return "default"
}

// editAccounts is agentctl account add, default and rm on the list and
// default as config.json holds them.
func editAccounts(list []accounts.Account, def string, e local.ConfigEdit) ([]accounts.Account, string, error) {
	def = defaultOf(list, def)
	switch e.Op {
	case "account-add":
		a := accounts.Account{Name: e.Name, Dir: e.Dir, Color: e.Color}
		if err := accounts.Validate(a); err != nil {
			return nil, "", err
		}
		if st, err := os.Stat(a.Path()); err != nil || !st.IsDir() {
			return nil, "", fmt.Errorf("no such folder: %s (log in once with CLAUDE_CONFIG_DIR=%s claude)", a.Path(), a.Dir)
		}
		replaced := false
		for i := range list {
			if list[i].Name == a.Name {
				list[i], replaced = a, true
			} else if list[i].Path() == a.Path() {
				return nil, "", fmt.Errorf("%s already uses that folder", list[i].Name)
			}
		}
		if !replaced {
			list = append(list, a)
		}
		if len(list) == 1 {
			def = a.Name
		}
	case "account-default":
		if _, ok := find(list, e.Name); !ok {
			return nil, "", fmt.Errorf("no account named %q", e.Name)
		}
		def = e.Name
	case "account-rm":
		i, ok := find(list, e.Name)
		if !ok {
			return nil, "", fmt.Errorf("no account named %q", e.Name)
		}
		list = append(list[:i], list[i+1:]...)
		if def == e.Name {
			def = ""
		}
	}
	return list, def, nil
}
