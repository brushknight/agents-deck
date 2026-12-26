package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// Focus modes (`agentctl set term …`).
const (
	TermITerm  = "iterm"  // select the agent's iTerm tab/pane (API) and bring the window up
	TermTmux   = "tmux"   // switch the terminal you used last to the agent (one-tab workflow)
	TermWindow = "window" // only bring the agent's own terminal window forward
)

// Settings that `agentctl set` can change, with their allowed values and help.
var Settings = map[string]struct {
	Values []string
	Help   string
}{
	"term":     {[]string{TermITerm, TermTmux, TermWindow}, "how focus shows an agent: iterm = select its iTerm tab, tmux = switch your last-used tab to it, window = just raise its window"},
	"restore":  {[]string{RestoreAsk, RestoreAuto}, "agents lost with the tmux server (crash, reboot): ask = keep them for `agentctl restore`, auto = bring them back right away"},
	"header":   {[]string{HeaderOn, HeaderOff}, "on = a band at the top of each agent terminal with its critter, name, status, context and cost; off = none"},
	"mouse":    {[]string{MouseTmux, MouseNative}, "tmux = wheel scrolls tmux history, drag selects and copies, click opens links; native = your terminal handles the mouse (its own scrollback)"},
	"sessions": {[]string{SessionsPick, SessionsAuto}, "Claude sessions started outside the deck (a terminal, the Claude app): pick = you add the ones you want, auto = each one joins the deck by itself (one you take off stays off)"},
}

// ConfigBroken says whether this process started on a broken config.json
// (config.json's owner keeps the flag; main wires it). Every Current* then
// answers its default, never what it could half read.
var ConfigBroken = func() bool { return false }

// readSettings reads config.json into c, a struct of the keys wanted. Left
// as it is when the file is missing, can't be read, or the process started
// on a broken file.
func readSettings(c any) {
	if ConfigBroken() {
		return
	}
	if b, err := os.ReadFile(paths.Config()); err == nil {
		_ = json.Unmarshal(b, c)
	}
}

// What happens to Claude sessions started outside the deck (`agentctl set sessions …`).
const (
	SessionsPick = "pick" // they join when you add them (agentctl add, Settings, a free cell)
	SessionsAuto = "auto" // each one joins by itself, unless you took it off the deck
)

// CurrentSessions reads the sessions mode from config.json (default pick).
func CurrentSessions() string {
	var c struct {
		Sessions string `json:"sessions"`
	}
	readSettings(&c)
	if c.Sessions == SessionsAuto {
		return SessionsAuto
	}
	return SessionsPick
}

// Mouse modes (`agentctl set mouse …`).
const (
	MouseNative = "native"
	MouseTmux   = "tmux"
)

// CurrentRestore reads the restore mode from config.json (default ask).
func CurrentRestore() string {
	var c struct {
		Restore string `json:"restore"`
	}
	readSettings(&c)
	if c.Restore == RestoreAuto {
		return RestoreAuto
	}
	return RestoreAsk
}

// CurrentMouse reads the mouse mode from config.json (default tmux).
func CurrentMouse() string {
	var c struct {
		Mouse string `json:"mouse"`
	}
	readSettings(&c)
	if c.Mouse == MouseNative {
		return MouseNative
	}
	return MouseTmux
}

// CurrentTerm reads the focus mode from config.json (re-read on every focus,
// so `agentctl set term` applies immediately).
func CurrentTerm() string {
	var c struct {
		Term string `json:"term"`
	}
	readSettings(&c)
	switch c.Term {
	case TermTmux, TermWindow:
		return c.Term
	}
	return TermITerm
}

// CheckSetting says whether agentctl set may set key to value. The CLI
// writes it through config.json's owner (configfile).
func CheckSetting(key, value string) error {
	s, ok := Settings[key]
	if !ok {
		keys := make([]string, 0, len(Settings))
		for k := range Settings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return fmt.Errorf("unknown setting %q (known: %s)", key, strings.Join(keys, ", "))
	}
	valid := false
	for _, v := range s.Values {
		valid = valid || v == value
	}
	if !valid {
		return fmt.Errorf("%s must be one of: %s", key, strings.Join(s.Values, ", "))
	}
	return nil
}
