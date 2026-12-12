//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/testguard"
)

// A built agentctl started with AGENTSTERM_TEST_GUARD set is guarded, as a
// test binary is: its first tmux command on the deck's default server
// panics, naming the variable. That is the path a test deck took to the
// live deck's server.
//
// Should the guard ever be lost, nothing real is reached all the same:
// TMUX_TMPDIR is an empty folder of the test's, so the default server's
// name points at a socket nobody listens on, and the data folder, HOME and
// the service's socket are the test's own.
func TestBuiltAgentctlIsGuardedByTheVariable(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool to build agentctl")
	}
	bin := t.TempDir()
	if out, err := exec.Command(gobin, "build", "-o", filepath.Join(bin, "agentctl"), ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(guarded bool) (string, error) {
		data := t.TempDir()
		if err := os.WriteFile(filepath.Join(data, "config.json"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		env := []string{"AGENTSTERM_HOME=" + data, "HOME=" + t.TempDir(), "TMUX_TMPDIR=" + t.TempDir(),
			"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
		if guarded {
			env = append(env, testguard.Env+"=1")
		}
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			switch k {
			case "AGENTSTERM_HOME", "HOME", "PATH", "TMUX_TMPDIR", "TMUX", "AGENTSTERM_SOCK", "AGENTSTERM_TMUX_SOCKET",
				"AGENTSTERM_LOCAL_ADDR", testguard.Env:
				continue
			}
			env = append(env, kv)
		}
		cmd := exec.Command(filepath.Join(bin, "agentctl"), "set", "mouse", "native")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	out, err := run(true)
	if err == nil || !strings.Contains(out, "testguard: a test reached the deck's own tmux server") || !strings.Contains(out, testguard.Env) {
		t.Fatalf("with %s set, agentctl wasn't stopped at the default server (%v):\n%s", testguard.Env, err, out)
	}
	// The control: without the variable the same command gets past that
	// point, so what stopped it above is the guard, not something else.
	if out, _ := run(false); strings.Contains(out, "testguard") {
		t.Fatalf("without %s, still guarded:\n%s", testguard.Env, out)
	}
}
