//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A demo deck never writes the data folder's config.json: agentctl set and
// link add go to the demo's own copy, and account edits are refused. The
// file stays byte for byte as it was.
func TestDemoDeckLeavesConfigAlone(t *testing.T) {
	env, _ := startDemoDeck(t, "r3l34s", "--still")
	var data, bin string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "AGENTSTERM_HOME="); ok {
			data = v
		}
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			bin, _, _ = strings.Cut(v, string(os.PathListSeparator))
		}
	}
	// A config.json like a real deck's: settings, ports, accounts and a key
	// from some other version, beside the addresses the demo serves on.
	path := filepath.Join(data, "config.json")
	var cfg map[string]any
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["term"], cfg["mouse"], cfg["someFutureKey"] = "iterm", "tmux", map[string]any{"kept": true}
	cfg["link"] = map[string]any{"ports": []any{map[string]any{"path": "/dev/cu.usbmodem-made-up", "baud": 115200}}}
	cfg["accounts"] = []any{map[string]any{"name": "work", "dir": filepath.Join(data, "work"), "color": "teal"},
		map[string]any{"name": "side", "dir": filepath.Join(data, "side"), "color": "pink"}}
	cfg["account"] = "work"
	before, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, error) {
		cmd := exec.Command(filepath.Join(bin, "agentctl"), args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := run("set", "term", "tmux"); err != nil || out != "term = tmux" {
		t.Errorf("set: %v %q", err, out)
	}
	if out, err := run("link", "add", "/dev/cu.another-made-up"); err != nil || !strings.Contains(out, "registered") {
		t.Errorf("link add: %v %q", err, out)
	}
	if out, err := run("account", "default", "side"); err == nil || !strings.Contains(out, "doesn't change your accounts") {
		t.Errorf("account default on a demo: %v %q", err, out)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Errorf("the demo deck wrote config.json:\n%s\nwas:\n%s", after, before)
	}
}
