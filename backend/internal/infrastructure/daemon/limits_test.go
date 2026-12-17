package daemon

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/application/readmodel/deck"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

// Status line reports and transcript hits land on the state, by account,
// and agents in an account that is out show until when.
func TestLimitsOnState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENTSTERM_HOME", filepath.Join(home, "data"))
	if err := accounts.Save([]accounts.Account{{Name: "personal", Dir: "~/.claude", Color: "sky"}, {Name: "work", Dir: "~/.claude-work", Color: "yellow"}}, "work"); err != nil {
		t.Fatal(err)
	}
	st := store.New(nil, "test", "0")
	view := deck.New(st)
	view.Accounts = deck.AccountFunc(accounts.Of)
	d := &Daemon{Store: st}
	d.startLimits()
	view.Limits = deck.LimitsFunc(d.LimitsState)
	defer func() { claude.LimitHit = nil }()

	resets := time.Now().Add(48 * time.Hour).Unix()
	body := []byte(`{"session_id":"s","rate_limits":{"seven_day":{"used_percentage":100,"resets_at":` + strconv.FormatInt(resets, 10) + `}}}`)
	if err := d.StatusLine(filepath.Join(home, ".claude-work"), body); err != nil {
		t.Fatal(err)
	}
	if err := d.StatusLine("", []byte(`{"rate_limits":{"seven_day":{"used_percentage":22,"resets_at":`+strconv.FormatInt(resets, 10)+`}}}`)); err != nil {
		t.Fatal(err)
	}
	// A Fable hit in the personal account, from its transcript.
	back := time.Now().UTC().Add(72 * time.Hour).Format("Jan 2 at 3pm")
	d.limitHit(filepath.Join(home, ".claude", "projects", "-p", "s.jsonl"), "You've hit your Fable limit · resets "+back+" (UTC). /model to switch models.", time.Now())

	work := &sessions.Entry{Account: "work"}
	work.A.ID, work.A.Tool, work.A.Model = "w1", "claude", "claude-opus-5-5"
	st.Add(work)
	snap := view.Snapshot()
	if len(snap.Limits) != 2 {
		t.Fatalf("limits: %+v", snap.Limits)
	}
	p, w := snap.Limits[0], snap.Limits[1]
	if p.Account != "personal" || p.Level != "near" || len(p.Windows) != 2 {
		t.Errorf("personal: %+v", p)
	}
	if w.Account != "work" || w.Level != "out" || w.Windows[0].Used != 100 {
		t.Errorf("work: %+v", w)
	}
	if got := snap.Agents[0].OutUntil; got.Unix() != resets {
		t.Errorf("the work agent is out until %d, got %v", resets, got)
	}
}

// B5: a test deck (its own data folder) turning on "Report usage from every
// Claude session" writes only its own accounts' folders, never ~/.claude.
func TestUsageEverySessionOnATestDeckLeavesHomeAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENTSTERM_HOME", filepath.Join(home, "deck-test", "data"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	real := filepath.Join(home, ".claude")
	one, two := filepath.Join(home, "deck-test", "claude"), filepath.Join(home, "deck-test", "claude2")
	for _, d := range []string{real, one, two} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	orig := []byte(`{"model": "opus"}`)
	if err := os.WriteFile(filepath.Join(real, "settings.json"), orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Save([]accounts.Account{{Name: "e2e", Dir: one, Color: "sky"}, {Name: "e2e2", Dir: two, Color: "yellow"}}, "e2e"); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{Agentctl: "/opt/deck-test/agentctl"}
	if err := d.UsageEverySession(true); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{one, two} {
		if b, _ := os.ReadFile(filepath.Join(dir, "settings.json")); !claude.IsDeckStatusLine(string(b)) {
			t.Errorf("%s: no deck status line:\n%s", dir, b)
		}
	}
	if err := d.UsageEverySession(false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(real, "settings.json")); string(b) != string(orig) {
		t.Errorf("~/.claude/settings.json changed:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(real, "settings.json.agents-deck.bak")); err == nil {
		t.Error("a backup was made in ~/.claude")
	}
}

func TestUsageDirs(t *testing.T) {
	home := "/home/robin/.claude"
	list := []accounts.Account{{Name: "home", Dir: home}, {Name: "work", Dir: "/home/robin/.claude-work"}}
	for _, c := range []struct {
		name      string
		separate  bool
		configDir string
		want      []string
	}{
		{"the real deck: home and every account", false, "", []string{home, "/home/robin/.claude-work"}},
		{"the real deck with CLAUDE_CONFIG_DIR", false, "/srv/claude", []string{home, "/srv/claude", "/home/robin/.claude-work"}},
		{"a test deck: never home, even as an account", true, "", []string{"/home/robin/.claude-work"}},
		{"a test deck never takes an inherited CLAUDE_CONFIG_DIR", true, "/home/robin/.claude-other", []string{"/home/robin/.claude-work"}},
		{"a test deck whose CLAUDE_CONFIG_DIR is home", true, home + "/", []string{"/home/robin/.claude-work"}},
	} {
		if got := usageDirs(c.separate, c.configDir, home, list); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// L1: a test deck started from the pane of an agent the real deck runs in
// another account inherits CLAUDE_CONFIG_DIR (that account's real folder):
// it leaves it alone, and ~/.claude reached through a symlinked account too.
func TestUsageEverySessionOnATestDeckIgnoresInheritedConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AGENTSTERM_HOME", filepath.Join(home, "deck-test", "data"))
	work := filepath.Join(home, ".claude-work")
	t.Setenv("CLAUDE_CONFIG_DIR", work)
	real, own := filepath.Join(home, ".claude"), filepath.Join(home, "deck-test", "claude")
	for _, d := range []string{real, own, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "deck-test", "claude-link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	orig := []byte(`{"model": "opus"}`)
	for _, d := range []string{real, work} {
		if err := os.WriteFile(filepath.Join(d, "settings.json"), orig, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := accounts.Save([]accounts.Account{{Name: "e2e", Dir: own, Color: "sky"}, {Name: "linked", Dir: link, Color: "yellow"}}, "e2e"); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{Agentctl: "/opt/deck-test/agentctl"}
	if err := d.UsageEverySession(true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(own, "settings.json")); !claude.IsDeckStatusLine(string(b)) {
		t.Errorf("its own account: no deck status line:\n%s", b)
	}
	for _, d := range []string{real, work} {
		if b, _ := os.ReadFile(filepath.Join(d, "settings.json")); string(b) != string(orig) {
			t.Errorf("%s/settings.json changed:\n%s", d, b)
		}
		if _, err := os.Stat(filepath.Join(d, "settings.json.agents-deck.bak")); err == nil {
			t.Errorf("a backup was made in %s", d)
		}
	}
}
