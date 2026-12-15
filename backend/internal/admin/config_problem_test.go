package admin

import (
	"os"
	"path/filepath"
	"testing"
)

// When config.json was broken at the start, Settings and the status line
// both carry the line that says what to fix, and Settings doesn't claim the
// network listener is on (the empty file can't say so). Without one,
// neither has the field.
func TestConfigProblemShown(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(filepath.Join(r.dir, "config.json"), []byte(`{"deviceAddr": ":7341"`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, problem := range []string{"", "config.json doesn't parse (unexpected end of JSON input)."} {
		r.a.ConfigProblem = problem
		_, sys := r.do(t, "GET", "/admin/v1/system", "")
		_, set := r.do(t, "GET", "/admin/v1/settings", "")
		got, has := sys["configProblem"]
		if problem == "" && has || problem != "" && got != problem {
			t.Errorf("system configProblem %v, want %q", got, problem)
		}
		got, has = set["configProblem"]
		if problem == "" && has || problem != "" && got != problem {
			t.Errorf("settings configProblem %v, want %q", got, problem)
		}
		if problem != "" && set["network"] != false {
			t.Errorf("settings network %v while the config is broken, want false", set["network"])
		}
	}
}

// While the deck runs closed on a broken config.json, Settings changes
// nothing (the file stays for its owner to fix), and the Agents page shows
// Codex, Orca, herdr and cmux off, whatever the file says.
func TestConfigProblemClosesSettings(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(r.dir, "config.json")
	body := `{"deviceAddr": 7341, "codex": true, "orca": true, "sound": false}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r.a.ConfigProblem = "config.json is broken (json: cannot unmarshal number)."
	if code, _ := r.do(t, "PATCH", "/admin/v1/settings", `{"sound": true}`); code == 200 {
		t.Error("a settings change went through")
	}
	if b, _ := os.ReadFile(path); string(b) != body {
		t.Errorf("config.json is now %q", b)
	}
	_, m := r.do(t, "GET", "/admin/v1/agents", "")
	tools, _ := m["tools"].([]any)
	off := 0
	for _, x := range tools {
		row := x.(map[string]any)
		switch row["id"] {
		case "codex", "orca", "herdr", "cmux":
			if row["state"] != "off" || row["on"] != false {
				t.Errorf("%v: %v", row["id"], row)
			}
			off++
		}
	}
	if off != 4 {
		t.Errorf("tools: %v", tools)
	}
}
