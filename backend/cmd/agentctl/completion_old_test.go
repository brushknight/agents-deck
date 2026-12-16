package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// A fleet for the completion scripts: two agents whose names start the same,
// two that share a name, and one with a colon in its name.
const oldScriptFleet = `{
  "server": {"name": "test lab"},
  "steady": true,
  "agents": [
    {"id": "d3s1gn", "slot": 0, "title": "Harbor Designer", "tool": "claude", "status": "idle",
     "cwd": "/work/harbor-design", "folder": "harbor-design", "lastActiveAgo": "10m"},
    {"id": "m4n4gr", "slot": 1, "title": "Harbor Manager", "tool": "claude", "status": "idle",
     "cwd": "/work/harbor", "folder": "harbor", "lastActiveAgo": "20m"},
    {"id": "tw1naa", "slot": 2, "title": "twin", "tool": "claude", "status": "idle",
     "cwd": "/work/twin-a", "folder": "twin-a", "lastActiveAgo": "30m"},
    {"id": "tw1nbb", "slot": 3, "title": "twin", "tool": "claude", "status": "idle",
     "cwd": "/work/twin-b", "folder": "twin-b", "lastActiveAgo": "40m"},
    {"id": "ap1v2x", "slot": 4, "title": "api:v2", "tool": "claude", "status": "idle",
     "cwd": "/work/api", "folder": "api", "lastActiveAgo": "50m"}
  ]
}`

// A shell keeps the completion script it loaded when it started, and calls
// whatever agentctl is installed now. Four scripts have been printed: the
// first read "value:description" lines with _describe, the next read
// tab-separated lines without asking for them, the next asked for them
// (AGENTCTL_COMPLETE_FORMAT=tsv), and the current one asks for names. Each,
// loaded the way a shell loads it, must offer plain names (the id when two
// agents share a name), list nothing else, and insert the name alone: Tab
// again cycles through them.
func TestCompletionFromEachScript(t *testing.T) {
	fleet := filepath.Join(t.TempDir(), "fleet.json")
	if err := os.WriteFile(fleet, []byte(oldScriptFleet), 0o600); err != nil {
		t.Fatal(err)
	}
	env := demoDeckWith(t, "ap1v2x", "--fixture", fleet)
	current, err := run(t, env, "completion", "zsh")
	if err != nil {
		t.Fatal(err, current)
	}
	scripts := map[string]string{"current": current}
	for name, file := range map[string]string{
		"describe":  "completion-before-tsv.zsh",
		"tsv":       "completion-tsv-no-format.zsh",
		"tsv-asked": "completion-tsv-asked.zsh",
	} {
		b, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		scripts[name] = string(b)
	}

	// write puts a script in a dir of its own as _agentctl.
	write := func(script string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "_agentctl"), []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	lines := []string{
		`agentctl attach Harbor\ Des`,  // 0: the start of a name with a space
		`agentctl attach Harbor`,       // 1: two names start the same
		"agentctl attach Harbor\t",     // 2: a second Tab lists them
		"agentctl attach Harbor\t\t",   // 3: a third picks the first
		"agentctl attach Harbor\t\t\t", // 4: a fourth the next
		`agentctl rm tw1na`,            // 5: a shared name, by its id
		`agentctl attach Harbor\ M`,    // 6: the other one
		"agentctl attach ",             // 7: everything, listed
	}
	check := func(t *testing.T, colonName string, got []completion) {
		t.Helper()
		want := []string{
			`agentctl attach Harbor\ Designer `,
			`agentctl attach Harbor\ `,
			`agentctl attach Harbor\ `,
			`agentctl attach Harbor\ Designer`,
			`agentctl attach Harbor\ Manager`,
			`agentctl rm tw1naa `,
			`agentctl attach Harbor\ Manager `,
		}
		for i, w := range want {
			c := got[i]
			if strings.TrimRight(c.buf, " ") != strings.TrimRight(w, " ") || (strings.HasSuffix(w, " ") && !strings.HasSuffix(c.buf, " ")) {
				t.Errorf("%q: got %q, want %q", lines[i], c.buf, w)
			}
			if strings.ContainsAny(c.buf, "\t:$") || strings.Contains(c.buf, "--") {
				t.Errorf("%q: a whole line was inserted: %q", lines[i], c.buf)
			}
		}
		if c := got[1]; !slices.Equal(c.cands, []string{"Harbor Designer", "Harbor Manager"}) {
			t.Errorf("Harbor: both agents, by name: %q", c.cands)
		}
		all := []string{"Harbor Designer", "Harbor Manager", "tw1naa", "tw1nbb", colonName}
		if c := got[7]; !slices.Equal(c.cands, all) {
			t.Errorf("everything: got %q, want %q", c.cands, all)
		}
		// The list shows the names as they are, not quoted for the line.
		if c := got[1]; !slices.Contains(c.shown, "Harbor Designer") || !slices.Contains(c.shown, "Harbor Manager") {
			t.Errorf("Harbor: the list shows %q", c.shown)
		}
		for _, c := range got {
			for _, s := range c.shown {
				if !slices.Contains(all, strings.TrimSpace(s)) {
					t.Errorf("the list shows more than names: %q", s)
				}
			}
		}
	}

	for _, name := range []string{"describe", "tsv", "tsv-asked", "current"} {
		script := scripts[name]
		// Names with a colon only go to the script that asks for names: an
		// older one gets the id.
		colonName := "ap1v2x"
		if name == "current" {
			colonName = "api:v2"
		}
		// As the shell setup sources it: compinit, then
		// source <(agentctl completion zsh) as it was when the shell started.
		t.Run(name+"/sourced", func(t *testing.T) {
			file := filepath.Join(write(script), "_agentctl")
			check(t, colonName, complete(t, append(env, "AGENTCTL_COMPLETION_SCRIPT="+file), lines...))
		})
		// From fpath, with a cached dump (compinit -C) and this script's
		// _agentctl ahead of the current one in fpath.
		t.Run(name+"/fpath", func(t *testing.T) {
			dirs := write(script) + ":" + write(current)
			dump := filepath.Join(t.TempDir(), "zcompdump")
			mk := exec.Command("zsh", "-fc", `fpath=(${(s.:.)1} $fpath); autoload -Uz compinit; compinit -u -d $2`, "zsh", dirs, dump)
			mk.Env = env
			if out, err := mk.CombinedOutput(); err != nil {
				t.Fatalf("dump: %v %s", err, out)
			}
			if b, _ := os.ReadFile(dump); !strings.Contains(string(b), "_agentctl") {
				t.Fatalf("the dump doesn't name _agentctl")
			}
			fenv := append(env, "AGENTCTL_COMPLETION_FPATH="+dirs, "AGENTCTL_COMPLETION_DUMP="+dump)
			if name == "current" {
				check(t, colonName, complete(t, fenv, lines...))
				return
			}
			// The older scripts only load on the first Tab and complete
			// from the second on.
			got := complete(t, fenv, append([]string{lines[0]}, lines...)...)
			check(t, colonName, got[1:])
		})
	}
}

func TestWriteCompletionsPlain(t *testing.T) {
	ts := []target{
		agentT("k3f9a2", "Fix the user's login", model.Idle),
		agentT("aaaaa1", "twin", model.Idle), agentT("aaaaa2", "Twin", model.Idle),
		agentT("c0l0n1", "api:v2", model.Idle),
		agentT("n0n4me", "", model.Idle),
	}
	for _, c := range []struct {
		colons bool
		want   string
	}{
		{false, "Fix the user's login\naaaaa1\naaaaa2\nc0l0n1\nn0n4me\n"},
		{true, "Fix the user's login\naaaaa1\naaaaa2\napi:v2\nn0n4me\n"},
	} {
		var b strings.Builder
		writeCompletions(&b, ts, c.colons)
		if b.String() != c.want {
			t.Errorf("colons %v: got\n%q\nwant\n%q", c.colons, b.String(), c.want)
		}
	}
}
