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
