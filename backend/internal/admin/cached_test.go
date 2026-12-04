package admin

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestStuckAfterSetting(t *testing.T) {
	r := newRig(t)
	os.WriteFile(r.a.Config, []byte(`{"term":"tmux"}`), 0o600)
	if _, got := r.do(t, "GET", "/admin/v1/settings", ""); got["stuckAfterMinutes"] != 30.0 {
		t.Errorf("default: %v", got["stuckAfterMinutes"])
	}
	if d := r.a.StuckAfter(); d != 30*time.Minute {
		t.Errorf("StuckAfter default: %v", d)
	}
	for _, bad := range []string{`{"stuckAfterMinutes":4}`, `{"stuckAfterMinutes":1441}`, `{"stuckAfterMinutes":-1}`, `{"stuckAfterMinutes":"30"}`} {
		if code, _ := r.do(t, "PATCH", "/admin/v1/settings", bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, out := r.do(t, "PATCH", "/admin/v1/settings", `{"stuckAfterMinutes":90}`); code != 200 {
		t.Fatalf("patch: %d %v", code, out)
	}
	if d := r.a.StuckAfter(); d != 90*time.Minute {
		t.Errorf("StuckAfter after the patch: %v", d)
	}
	if cfg, _ := os.ReadFile(r.a.Config); !strings.Contains(string(cfg), `"stuckAfter": 90`) || !strings.Contains(string(cfg), `"term": "tmux"`) {
		t.Errorf("config.json:\n%s", cfg)
	}
	if code, _ := r.do(t, "PATCH", "/admin/v1/settings", `{"stuckAfterMinutes":0}`); code != 200 || r.a.StuckAfter() != 0 {
		t.Errorf("0 turns it off: %d %v", code, r.a.StuckAfter())
	}
	// A value out of range in config.json (edited by hand) reads as the default.
	os.WriteFile(r.a.Config, []byte(`{"stuckAfter": 3}`), 0o600)
	if _, got := r.do(t, "GET", "/admin/v1/settings", ""); got["stuckAfterMinutes"] != 30.0 {
		t.Errorf("out of range: %v", got["stuckAfterMinutes"])
	}
}

func TestTrafficDaysSetting(t *testing.T) {
	r := newRig(t)
	os.WriteFile(r.a.Config, []byte(`{}`), 0o600)
	if _, got := r.do(t, "GET", "/admin/v1/settings", ""); got["trafficDays"] != 90.0 || r.a.TrafficDays() != 90 {
		t.Errorf("default: %v %d", got["trafficDays"], r.a.TrafficDays())
	}
	for _, bad := range []string{`{"trafficDays":0}`, `{"trafficDays":3651}`, `{"trafficDays":1.5}`} {
		if code, _ := r.do(t, "PATCH", "/admin/v1/settings", bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, out := r.do(t, "PATCH", "/admin/v1/settings", `{"trafficDays":30}`); code != 200 || r.a.TrafficDays() != 30 {
		t.Errorf("patch: %d %v, now %d", code, out, r.a.TrafficDays())
	}
	if cfg, _ := os.ReadFile(r.a.Config); !strings.Contains(string(cfg), `"trafficDays": 30`) {
		t.Errorf("config.json:\n%s", cfg)
	}
}

func TestCountMessagesSetting(t *testing.T) {
	r := newRig(t)
	os.WriteFile(r.a.Config, []byte(`{}`), 0o600)
	if _, got := r.do(t, "GET", "/admin/v1/settings", ""); got["countMessages"] != true || !r.a.CountMessages() {
		t.Errorf("default: %v", got["countMessages"])
	}
	if code, _ := r.do(t, "PATCH", "/admin/v1/settings", `{"countMessages":false}`); code != 200 || r.a.CountMessages() {
		t.Errorf("off: %d %v", code, r.a.CountMessages())
	}
	if _, got := r.do(t, "GET", "/admin/v1/settings", ""); got["countMessages"] != false {
		t.Errorf("after: %v", got["countMessages"])
	}
}
