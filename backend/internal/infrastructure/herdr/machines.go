package herdr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Bin is the herdr binary: on PATH, else in the folders herdr's installers
// use (a service started at login has a short PATH). "" when there is none.
// Never a relative path: exec.LookPath refuses one found through the
// working folder.
func Bin() string {
	if p, err := exec.LookPath("herdr"); err == nil && filepath.IsAbs(p) {
		return p
	}
	var dirs []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, ".cargo", "bin"))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	for _, d := range dirs {
		p := filepath.Join(d, "herdr")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// Machine is one of the SSH machines saved in herdr (herdr machine add).
type Machine struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

// Machines are the enabled machines saved in herdr: `herdr machine list
// --json`, which reads herdr's local file and doesn't use the network. It
// stops when ctx ends.
func Machines(ctx context.Context, bin string) ([]Machine, error) {
	c := CLIClient{Bin: bin, Ctx: ctx}
	out, err := c.local(CLIReadTimeout, "machine", "list", "--json")
	if err != nil {
		return nil, err
	}
	var all []Machine
	if err := json.Unmarshal(out, &all); err != nil {
		return nil, fmt.Errorf("herdr machine list: %v", err)
	}
	var on []Machine
	for _, m := range all {
		if m.Enabled && m.ID != "" {
			if m.Label == "" {
				m.Label = m.ID
			}
			on = append(on, m)
		}
	}
	return on, nil
}
