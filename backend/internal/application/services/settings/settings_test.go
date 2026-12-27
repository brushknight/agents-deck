package settings

import (
	"context"
	"errors"
	"fmt"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/placement"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/accountcolor"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/accountdefault"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/settingspatch"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/clilink"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/login"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/cpuguard"
	"github.com/brushknight/agents-deck/backend/internal/domain/pets"
)

// memConfig is config.json in memory; it counts the edits.
type memConfig struct {
	cfg    map[string]any
	broken error
	edits  int
}

func (m *memConfig) Read() map[string]any { return maps.Clone(m.cfg) }
func (m *memConfig) Broken() error        { return m.broken }
func (m *memConfig) Edit(fn func(cfg map[string]any) error) error {
	if m.broken != nil {
		return m.broken
	}
	c := maps.Clone(m.cfg)
	if err := fn(c); err != nil {
		return err
	}
	m.edits++
	m.cfg = c
	return nil
}

// host records what the service asks of this computer, in order.
type host struct {
	log     []string
	login   *login.Registration
	demo    bool
	noWifi  bool
	trayErr error
	wifiErr error
}

func (h *host) did(f string, a ...any) { h.log = append(h.log, fmt.Sprintf(f, a...)) }

// hostLogin, hostTray and noCLI are the machine's ports, recording on the host.
type hostLogin struct{ h *host }

func (l hostLogin) Available() bool                  { return l.h.login != nil }
func (l hostLogin) Registration() login.Registration { return *l.h.login }
func (l hostLogin) Later(on bool)                    { l.h.did("login %v", on) }

type hostTray struct{ h *host }

func (t hostTray) Available() bool   { return true }
func (t hostTray) Enabled() bool     { return false }
func (t hostTray) Set(on bool) error { t.h.did("tray %v", on); return t.h.trayErr }

type noCLI struct{}

func (noCLI) State() clilink.State { return clilink.State{} }
func (noCLI) Set(bool) error       { return nil }

func (h *host) CanReportUsage() bool      { return true }
func (h *host) ReportUsage(on bool) error { h.did("usage %v", on); return nil }
func (h *host) HasRegistry() bool         { return true }
func (h *host) Magic() devices.Magic      { return devices.Magic{} }
func (h *host) SetMagic(m devices.Magic) error {
	h.did("magic %v", m.On)
	return nil
}
func (h *host) WifiSSID() string { return "Lab" }
func (h *host) CanSetWifi() bool { return !h.noWifi }
func (h *host) SetWifi(ssid, password string, forget bool) error {
	h.did("wifi %s %v", ssid, forget)
	return h.wifiErr
}
func (h *host) SendWifiToUSB() []string         { h.did("send"); return []string{"made-up-board"} }
func (h *host) StuckAfterChanged(minutes int)   { h.did("stuck %d", minutes) }
func (h *host) CountMessagesChanged(on bool)    { h.did("messages %v", on) }
func (h *host) Touch()                          { h.did("touch") }
func (h *host) GuardChanged(g cpuguard.Setting) { h.did("guard %d", g.Limit) }
func (h *host) NetworkRunning() bool            { return true }
func (h *host) ConfigProblem() string           { return "" }
func (h *host) Demo() bool                      { return h.demo }

type book struct {
	err error
	log []string
}

func (b *book) SetDefault(name string) error { b.log = append(b.log, "default "+name); return b.err }
func (b *book) SetColor(name, color string) error {
	b.log = append(b.log, "color "+name+" "+color)
	return b.err
}

func rig() (*Service, *memConfig, *host, *book) {
	cfg := &memConfig{cfg: map[string]any{"term": "tmux"}}
	h := &host{login: &login.Registration{Kind: "launchd"}}
	b := &book{}
	return NewService(cfg, h, Machine{Login: hostLogin{h}, Tray: hostTray{h}, CLI: noCLI{}}, b, func() time.Time { return time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC) }), cfg, h, b
}

func patch(s *Service, body string) (map[string]any, error) {
	return s.Patch(context.Background(), settingspatch.SettingsPatchCommand{Body: strings.NewReader(body)})
}

// A patch runs in one order: the magic trick, config.json in one edit,
// what the service keeps in memory, then usage, Wi-Fi, the tray and start
// at login, which goes last, after the answer.
func TestPatchOrder(t *testing.T) {
	s, cfg, h, _ := rig()
	res, err := patch(s, `{"magic":{"on":false},"stuckAfterMinutes":45,"countMessages":false,"cpuGuard":{"limit":80},
		"usageEverySession":true,"wifi":{"ssid":"Lab","password":"correct horse","send":true},"startAtLogin":true,"sound":true}`)
	if err != nil {
		t.Fatal(err)
	}
	want := "magic false|stuck 45|messages false|touch|guard 80|usage true|wifi Lab false|send|tray true|login true"
	if got := strings.Join(h.log, "|"); got != want {
		t.Errorf("order:\n%s\nwant\n%s", got, want)
	}
	if cfg.edits != 1 {
		t.Errorf("%d edits of config.json, want one", cfg.edits)
	}
	if cfg.cfg["term"] != "tmux" || cfg.cfg["sound"] != true || cfg.cfg["stuckAfter"] != 45 {
		t.Errorf("config: %v", cfg.cfg)
	}
	if res["message"] != "The service now starts when you log in. It restarts to apply this." || res["sent"] == nil {
		t.Errorf("answer: %v", res)
	}
	if strings.Contains(fmt.Sprint(cfg.cfg, res), "correct horse") {
		t.Error("the Wi-Fi password was kept or sent back")
	}
}

// A check that fails writes nothing and reaches nothing; the answer is
// the API's status and words.
func TestPatchRefusals(t *testing.T) {
	for body, want := range map[string]string{
		`nope`:                                     "400 the body is not valid JSON",
		`{"updates":"weekly"}`:                     `400 updates must be "notify", "auto" or "off"`,
		`{"stuckAfterMinutes":3}`:                  "400 stuckAfterMinutes is 0 (never) or 5 to 1440",
		`{"petStep":1}`:                            "400 step must be 1.05 to 3",
		`{"cpuGuard":{"limit":7},"sound":true}`:    "400 cpuGuard.limit must be 60 to 95",
		`{"wifi":{"ssid":"x","password":"short"}}`: "400 a Wi-Fi password has 8 to 63 characters (or 64 hex digits); leave it empty for an open network",
	} {
		s, cfg, h, _ := rig()
		_, err := patch(s, body)
		var no *apperrors.Refusal
		if !errors.As(err, &no) || fmt.Sprintf("%d %s", no.Status, no.Reason) != want {
			t.Errorf("%s: %v, want %s", body, err, want)
		}
		if cfg.edits != 0 || len(h.log) != 0 {
			t.Errorf("%s: %d edits, %v", body, cfg.edits, h.log)
		}
	}
	s, _, h, _ := rig()
	h.login = nil
	if _, err := patch(s, `{"startAtLogin":true}`); err == nil || err.Error() != "starting at login is not available on this platform" {
		t.Errorf("no login: %v", err)
	}
	// A broken config.json: nothing kept in memory changes.
	s, cfg, h, _ := rig()
	cfg.broken = errors.New("config.json was broken when the service started")
	_, err := patch(s, `{"stuckAfterMinutes":45,"sound":true}`)
	var no *apperrors.Refusal
	if !errors.As(err, &no) || no.Status != 500 || no.Reason != cfg.broken.Error() || len(h.log) != 0 {
		t.Errorf("broken: %v %v", err, h.log)
	}
}

// The accounts: a demo deck changes none and reads no body, an unknown
// name is 404, and a change tells the screens.
func TestAccounts(t *testing.T) {
	s, _, h, b := rig()
	ctx := context.Background()
	if _, err := s.AccountColor(ctx, accountcolor.AccountColorCommand{Account: "work", Body: strings.NewReader(`{"color":"yellow"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AccountDefault(ctx, accountdefault.AccountDefaultCommand{Account: "side"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(b.log, "|") != "color work yellow|default side" || strings.Join(h.log, "|") != "touch|touch" {
		t.Errorf("%v %v", b.log, h.log)
	}
	if _, err := s.AccountColor(ctx, accountcolor.AccountColorCommand{Account: "work", Body: strings.NewReader(`{"color":"orange"}`)}); err == nil ||
		err.Error() != "color must be one of the hat colours" {
		t.Errorf("orange: %v", err)
	}
	b.err = fmt.Errorf("wrapped: %w", ErrNoAccount)
	if _, err := s.AccountDefault(ctx, accountdefault.AccountDefaultCommand{Account: "nobody"}); err == nil || err.Error() != "no account called nobody" {
		t.Errorf("nobody: %v", err)
	}
	b.err = errors.New("account folder: give a full path")
	h.log = nil
	var no *apperrors.Refusal
	if _, err := s.AccountDefault(ctx, accountdefault.AccountDefaultCommand{Account: "side"}); !errors.As(err, &no) || no.Status != 400 || len(h.log) != 0 {
		t.Errorf("bad: %v, told the screens: %v", err, h.log)
	}
	h.demo, h.log, b.log = true, nil, nil
	body := &unread{}
	if _, err := s.AccountColor(ctx, accountcolor.AccountColorCommand{Account: "work", Body: body}); err == nil ||
		err.Error() != "a demo deck doesn't change your accounts" || body.read || len(b.log) != 0 || len(h.log) != 0 {
		t.Errorf("demo: %v %v %v", err, b.log, h.log)
	}
}

type unread struct{ read bool }

func (u *unread) Read([]byte) (int, error) { u.read = true; return 0, io.EOF }

// Every message here needs admin and works on this computer only.
func TestLocalOnly(t *testing.T) {
	b := bus.New(nil, nil, nil)
	s, _, _, _ := rig()
	Register(b, s)
	msgs := b.Messages()
	if len(msgs) != 4 {
		t.Fatalf("%d messages", len(msgs))
	}
	for _, m := range msgs {
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s: %s on %s", m.Name(), m.Need(), m.Surface())
		}
	}
	net := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network)
	if _, err := bus.Send[settingspatch.SettingsPatchCommand, map[string]any](context.Background(), b,
		settingspatch.SettingsPatchCommand{Body: strings.NewReader(`{}`), Caller: net}); !errors.Is(err, apperrors.ErrLocalOnly) {
		t.Errorf("from the network: %v", err)
	}
}

// The magic trick is set before the Wi-Fi network is checked, as it always
// was: a patch with both and a bad password has set the trick, and wrote
// nothing to config.json.
func TestPatchMagicBeforeWifiCheck(t *testing.T) {
	s, cfg, h, _ := rig()
	_, err := patch(s, `{"magic":{"on":false},"wifi":{"ssid":"x","password":"short"}}`)
	var no *apperrors.Refusal
	if !errors.As(err, &no) || no.Status != 400 || strings.Join(h.log, "|") != "magic false" || cfg.edits != 0 {
		t.Errorf("%v %v %d", err, h.log, cfg.edits)
	}
}

// Wi-Fi that can't be set is refused after config.json was written and the
// service told, as it always was.
func TestPatchWifiAfterConfig(t *testing.T) {
	s, cfg, h, _ := rig()
	h.noWifi = true
	_, err := patch(s, `{"sound":true,"stuckAfterMinutes":45,"wifi":{"ssid":"Lab","password":"correct horse"}}`)
	var no *apperrors.Refusal
	if !errors.As(err, &no) || no.Status != 503 || cfg.cfg["sound"] != true || strings.Join(h.log, "|") != "stuck 45|touch" {
		t.Errorf("%v %v %v", err, cfg.cfg, h.log)
	}
}

// Wi-Fi: a failure is the answer; a network forgotten is never sent to
// boards, and needs no password.
func TestPatchWifi(t *testing.T) {
	s, _, h, _ := rig()
	res, err := patch(s, `{"wifi":{"forget":true,"send":true}}`)
	if err != nil || res["sent"] != nil || strings.Join(h.log, "|") != "wifi  true" {
		t.Errorf("forget: %v %v %v", err, res, h.log)
	}
	s, _, h, _ = rig()
	h.wifiErr = errors.New("the secret store said no")
	_, err = patch(s, `{"wifi":{"ssid":"Lab","password":"correct horse","send":true}}`)
	var no *apperrors.Refusal
	if !errors.As(err, &no) || no.Status != 500 || no.Reason != "the secret store said no" || strings.Contains(strings.Join(h.log, "|"), "send") {
		t.Errorf("failed: %v %v", err, h.log)
	}
}

// Start at login and the tray app: a tray failure is the answer; a
// registration with a note is made again; one that is right is left alone;
// turning it off stops the service.
func TestPatchStartAtLogin(t *testing.T) {
	s, _, h, _ := rig()
	h.trayErr = errors.New("its folder is a file")
	_, err := patch(s, `{"startAtLogin":true}`)
	if err == nil || err.Error() != "the tray app's autostart entry: its folder is a file" || strings.Contains(strings.Join(h.log, "|"), "login") {
		t.Errorf("tray: %v %v", err, h.log)
	}
	for _, c := range []struct {
		login     login.Registration
		body, log string
		message   any
	}{
		{login.Registration{Registered: true, Note: "registered for another agentctl"}, `{"startAtLogin":true}`, "tray true|login true",
			"The service now starts when you log in. It restarts to apply this."},
		{login.Registration{Registered: true}, `{"startAtLogin":true}`, "tray true", nil},
		{login.Registration{Registered: true}, `{"startAtLogin":false}`, "tray false|login false",
			"The service no longer starts when you log in. It stops now: start it again from the app or with agentctl serve."},
		{login.Registration{}, `{"startAtLogin":false}`, "tray false", nil},
	} {
		s, _, h, _ := rig()
		h.login = &c.login
		res, err := patch(s, c.body)
		if err != nil || strings.Join(h.log, "|") != c.log || res["message"] != c.message {
			t.Errorf("%+v %s: %v %v %v", c.login, c.body, err, h.log, res["message"])
		}
	}
}

// The body is read up to 16 KiB: a longer one is cut there, so it isn't
// valid JSON.
func TestPatchBodyLimit(t *testing.T) {
	body := func(n int) string {
		head := `{"sound":true,"pad":"`
		return head + strings.Repeat("x", n-len(head)-2) + `"}`
	}
	s, cfg, _, _ := rig()
	if _, err := patch(s, body(16384)); err != nil || cfg.cfg["sound"] != true {
		t.Errorf("16384 bytes: %v", err)
	}
	if _, err := patch(s, body(16385)); err == nil || err.Error() != "the body is not valid JSON" {
		t.Errorf("16385 bytes: %v", err)
	}
}

// What a patch writes for the network and the pets, and how stored values
// read back.
func TestPatchWritesAndReads(t *testing.T) {
	s, cfg, _, _ := rig()
	cfg.cfg["pets"] = map[string]any{"on": false, "firstLevel": 20000.0, "step": 1.5}
	cfg.cfg["restore"], cfg.cfg["sessions"] = "never", "all"
	if _, err := patch(s, `{"network":true,"petStep":2}`); err != nil {
		t.Fatal(err)
	}
	if cfg.cfg["deviceAddr"] != ":7341" {
		t.Errorf("network on: %v", cfg.cfg["deviceAddr"])
	}
	if c, ok := cfg.cfg["pets"].(pets.Config); !ok || c.On || c.FirstLevel != 20000 || c.Step != 2 {
		t.Errorf("pets kept from the stored ones: %#v", cfg.cfg["pets"])
	}
	if _, err := patch(s, `{"network":false}`); err != nil || cfg.cfg["deviceAddr"] != "" {
		t.Errorf("network off: %v %v", err, cfg.cfg["deviceAddr"])
	}
	if now := s.Now(); now.Restore != RestoreAsk || now.Sessions != SessionsPick || now.Network {
		t.Errorf("stored values read: %s %s %v", now.Restore, now.Sessions, now.Network)
	}
}

// workspace is the shared feed's settings, in memory.
type workspace struct{ onAway string }

func (w *workspace) OnAway() string           { return w.onAway }
func (w *workspace) SetOnAway(v string) error { w.onAway = v; return nil }

// onAway is a workspace setting: on the feed when there is one (config.json's
// is read only while the feed has none), else in config.json.
func TestOnAway(t *testing.T) {
	s, cfg, _, _ := rig()
	if s.Now().OnAway != OnAwayAsk {
		t.Fatalf("default: %q", s.Now().OnAway)
	}
	if _, err := patch(s, `{"onAway":"nothing"}`); err != nil || cfg.cfg["onAway"] != "nothing" || s.Now().OnAway != "nothing" {
		t.Fatalf("no feed: %v %v", err, cfg.cfg["onAway"])
	}
	w := &workspace{}
	s.Workspace = w
	if s.Now().OnAway != "nothing" {
		t.Fatal("config.json's onAway isn't read while the feed has none")
	}
	if _, err := patch(s, `{"onAway":"ask"}`); err != nil || w.onAway != "ask" || cfg.cfg["onAway"] != "nothing" || s.Now().OnAway != "ask" {
		t.Fatalf("with a feed: %v feed %q config %v", err, w.onAway, cfg.cfg["onAway"])
	}
	if _, err := patch(s, `{"onAway":"later"}`); err == nil {
		t.Fatal("a bad onAway passed")
	}
	// The feed can't be opened: refused, config.json left alone.
	s.Workspace, s.WorkspaceOff = nil, "the shared feed (feed.db) can't be opened"
	if _, err := patch(s, `{"onAway":"ask"}`); err == nil || cfg.cfg["onAway"] != "nothing" {
		t.Fatalf("while the feed is off: %v, config %v", err, cfg.cfg["onAway"])
	}
}

type placementFake struct {
	r         placement.Rules
	confirmed int
}

func (p *placementFake) ConfirmRules(want []placement.Confirm) ([]string, []placement.Skipped, error) {
	var got []string
	var skipped []placement.Skipped
	for _, c := range want {
		found := false
		for k, w := range p.r.Writers {
			if w.Key == c.Rule && w.Stamp == c.Stamp {
				w.Trusted, found = true, true
				p.r.Writers[k] = w
				got = append(got, c.Rule)
			}
		}
		if !found {
			skipped = append(skipped, placement.Skipped{Rule: c.Rule, Why: "written again"})
		}
	}
	p.confirmed += len(got)
	return got, skipped, nil
}

func (p *placementFake) Placement() placement.Rules { return p.r }
func (p *placementFake) DropUnknownRules(known []string) ([]string, error) {
	var got []string
	if p.r.Default != "" && !slices.Contains(known, p.r.Default) {
		p.r.Default, got = "", append(got, "startOn")
	}
	for t, m := range p.r.Tags {
		if !slices.Contains(known, m) {
			delete(p.r.Tags, t)
			got = append(got, "startByTag/"+t)
		}
	}
	return got, nil
}
func (p *placementFake) SetStartOn(m string) error { p.r.Default = m; return nil }
func (p *placementFake) SetStartTag(t, m string) error {
	if p.r.Tags == nil {
		p.r.Tags = map[string]string{}
	}
	if m == "" {
		delete(p.r.Tags, t)
	} else {
		p.r.Tags[t] = m
	}
	return nil
}

// Where new agents start: a workspace setting naming one of its machines.
func TestPlacementSettings(t *testing.T) {
	s, _, _, _ := rig()
	if _, err := patch(s, `{"startOn":"attic"}`); err == nil {
		t.Fatal("set with no workspace")
	}
	p := &placementFake{}
	s.Placement, s.Machines = p, func() []string { return []string{"studio", "attic"} }
	if _, err := patch(s, `{"startOn":"attic","startByTag":{"ios":"studio","web":"attic"}}`); err != nil {
		t.Fatal(err)
	}
	if st := s.Now(); st.StartOn != "attic" || st.StartByTag["ios"] != "studio" || len(st.StartByTag) != 2 {
		t.Fatalf("%+v %+v", st.StartOn, st.StartByTag)
	}
	if _, err := patch(s, `{"startByTag":{"web":null},"startOn":""}`); err != nil || len(p.r.Tags) != 1 || p.r.Default != "" {
		t.Fatalf("%v %+v", err, p.r)
	}
	for _, bad := range []string{`{"startOn":"cellar"}`, `{"startByTag":{"ios":"cellar"}}`, `{"startByTag":{"a tag":"attic"}}`} {
		if _, err := patch(s, bad); err == nil {
			t.Errorf("%s passed", bad)
		}
	}
	if s.Now().StartByTag == nil {
		t.Error("startByTag is null, want {}")
	}
}

// A PATCH that would leave more than 50 tag rules changes nothing; the
// rules show who set them; confirm trusts another machine's.
func TestPlacementSettingsWholeAndWriters(t *testing.T) {
	s, _, _, _ := rig()
	p := &placementFake{r: placement.Rules{Default: "attic", Tags: map[string]string{}, Writers: map[string]placement.Writer{
		"": {Machine: "attic", At: time.UnixMilli(1_700_000_000_000), Key: "startOn", Stamp: clock.Timestamp{Wall: 1_700_000_000_000, Node: "attic"}},
	}}}
	for i := 0; i < 49; i++ {
		p.r.Tags[fmt.Sprintf("t%02d", i)] = "studio"
	}
	p.r.Tags["gone"] = "cellar" // a machine the workspace no longer has
	s.Placement, s.Machines = p, func() []string { return []string{"studio", "attic"} }
	if _, err := patch(s, `{"startOn":"studio","startByTag":{"x1":"attic"}}`); err == nil {
		t.Fatal("51 tag rules passed")
	}
	if p.r.Default != "attic" || len(p.r.Tags) != 50 {
		t.Fatalf("a refused PATCH changed something: %q, %d tags", p.r.Default, len(p.r.Tags))
	}
	if _, err := patch(s, `{"startByTag":{"x1":"attic","gone":null}}`); err != nil {
		t.Fatalf("swapping one rule for another: %v", err)
	}
	rules := s.Now().StartRules
	if len(rules) == 0 || rules[0].Tag != "" || rules[0].By != "attic" || rules[0].Confirmed || rules[0].At != 1_700_000_000_000 {
		t.Fatalf("startOn rule %+v", rules)
	}
	if rules[0].Rule != "startOn" || rules[0].Stamp.Node != "attic" {
		t.Fatalf("startOn rule has no key or stamp: %+v", rules[0])
	}
	res, err := patch(s, `{"confirmStartRules":[{"rule":"startOn","stamp":{"wall":1700000000000,"logical":0,"node":"attic"}},`+
		`{"rule":"startByTag/t01","stamp":{"wall":1,"logical":0,"node":"x"}}]}`)
	if err != nil || fmt.Sprint(res["confirmed"]) != "[startOn]" || !s.Now().StartRules[0].Confirmed {
		t.Fatalf("confirm: %v %v %+v", err, res, s.Now().StartRules[0])
	}
	if sk, _ := res["skipped"].([]placement.Skipped); len(sk) != 1 || sk[0].Rule != "startByTag/t01" {
		t.Fatalf("a rule written again since it was shown wasn't skipped: %v", res["skipped"])
	}
	p.r.Tags["old"] = "cellar"
	for _, r := range s.Now().StartRules {
		if r.Tag == "old" && !r.Unknown {
			t.Errorf("a rule for a machine the workspace lacks isn't flagged: %+v", r)
		}
	}
}

// A rule naming a machine not in the workspace says so plainly; dropping
// such rules is a PATCH a person sends, and only those go. Not knowing the
// workspace's machines drops nothing.
func TestPlacementUnknownMachineRules(t *testing.T) {
	s, _, _, _ := rig()
	p := &placementFake{r: placement.Rules{Default: "home-1", Tags: map[string]string{"ios": "home-1", "web": "attic"}}}
	machines := []string{"studio", "attic"}
	s.Placement, s.Machines = p, func() []string { return machines }
	st := s.Now()
	notes := map[string]string{}
	for _, r := range st.StartRules {
		notes[r.Rule] = r.Note
	}
	if notes["startOn"] != "home-1 is not in this workspace: this rule never matches" || notes["startByTag/web"] != "" {
		t.Fatalf("notes: %v", notes)
	}
	res, err := patch(s, `{"dropUnknownStartRules":true}`)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := res["dropped"].([]string)
	slices.Sort(got)
	if !slices.Equal(got, []string{"startByTag/ios", "startOn"}) || p.r.Tags["web"] != "attic" || p.r.Default != "" {
		t.Fatalf("dropped %v, left %+v", res["dropped"], p.r)
	}
	p.r.Tags["ios"] = "home-1"
	machines = nil
	if _, err := patch(s, `{"dropUnknownStartRules":true}`); err == nil || p.r.Tags["ios"] != "home-1" {
		t.Fatalf("no machines known: %v, %+v", err, p.r)
	}
}
