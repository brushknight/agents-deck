package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A fleet for the older scripts: two agents whose names start the same, two
// that share a name, and one with a colon in its name.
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
// whatever agentctl is installed now. Three scripts are in use: the first read
// "value:description" lines with _describe, the next read tab-separated lines
// without asking for them, the current one asks (AGENTCTL_COMPLETE_FORMAT=tsv).
// Each, loaded the way a shell loads it, must insert the name alone, or the id
// when the name doesn't tell one agent: never a whole line with its colon,
// description or tabs.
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
	scripts := map[string]string{}
	for name, file := range map[string]string{"describe": "completion-before-tsv.zsh", "tsv": "completion-tsv-no-format.zsh"} {
		b, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		scripts[name] = string(b)
	}
	scripts["current"] = current

	// write puts a script in a dir of its own as _agentctl.
	write := func(script string) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "_agentctl"), []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	lines := []string{
		`agentctl attach Harbor\ Des`, // 0: the start of a name with a space
		`agentctl attach Harbor`,      // 1: two names start the same
		`agentctl rm tw1na`,           // 2: a shared name, by its id
		`agentctl attach ap1`,         // 3: a name with a colon, by its id
		`agentctl attach Harbor\ M`,   // 4: the other one
	}
	check := func(t *testing.T, got []completion) {
		t.Helper()
		want := []string{
			`agentctl attach Harbor\ Designer `,
			`agentctl attach Harbor\ `,
			`agentctl rm tw1naa `,
			`agentctl attach ap1v2x `,
			`agentctl attach Harbor\ Manager `,
		}
		for i, c := range got {
			if c.buf != want[i] {
				t.Errorf("%s: got %q, want %q", lines[i], c.buf, want[i])
			}
			if strings.ContainsAny(c.buf, "\t:$") || strings.Contains(c.buf, "--") {
				t.Errorf("%s: a whole line was inserted: %q", lines[i], c.buf)
			}
		}
		if c := got[1]; !slices.Contains(c.cands, "Harbor Designer") || !slices.Contains(c.cands, "Harbor Manager") {
			t.Errorf("Harbor: both agents must be offered: %q", c.cands)
		}
	}

	for _, name := range []string{"describe", "tsv", "current"} {
		script := scripts[name]
		// As the shell setup sources it: compinit, then
		// source <(agentctl completion zsh) as it was when the shell started.
		t.Run(name+"/sourced", func(t *testing.T) {
			file := filepath.Join(write(script), "_agentctl")
			check(t, complete(t, append(env, "AGENTCTL_COMPLETION_SCRIPT="+file), lines...))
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
				check(t, complete(t, fenv, lines...))
				return
			}
			// The older scripts only load on the first Tab and complete
			// from the second on.
			got := complete(t, fenv, append([]string{lines[0]}, lines...)...)
			check(t, got[1:])
		})
	}
}

func TestBareValues(t *testing.T) {
	var b strings.Builder
	compLine(&b, "Blue Heron", "Blue Heron    q7m2xd    -- idle · active 2h ago · ~/src/heron", false)
	compLine(&b, "q7m2xd", "", true)
	compLine(&b, "api:v2", "api:v2  -- running", false)
	compLine(&b, "k2v9pd", "", true)
	compLine(&b, "x:y", "x:y  -- an account", false)
	compLine(&b, "w4n8tz", "twin  w4n8tz  -- idle", false)
	var out strings.Builder
	bareValues(&out, b.String())
	want := "Blue Heron\nk2v9pd\nw4n8tz\n"
	if out.String() != want {
		t.Errorf("got\n%q\nwant\n%q", out.String(), want)
	}
}
