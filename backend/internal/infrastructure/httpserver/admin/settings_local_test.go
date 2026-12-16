package admin

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/accounts"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/paths"
)

// settingsCalls are the settings and accounts routes, one request each.
var settingsCalls = []struct{ method, path, body string }{
	{"GET", "/admin/v1/settings", ""},
	{"PATCH", "/admin/v1/settings", `{"sound":true,"stuckAfterMinutes":45}`},
	{"POST", "/admin/v1/accounts/side/default", ""},
	{"POST", "/admin/v1/accounts/work/color", `{"color":"yellow"}`},
}

// twoAccounts sets up the accounts work (the default) and side.
func twoAccounts(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	if err := accounts.Save([]accounts.Account{
		{Name: "work", Dir: filepath.Join(home, "work"), Color: "teal"},
		{Name: "side", Dir: filepath.Join(home, "side"), Color: "pink"},
	}, "work"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = accounts.Save(nil, "") })
}

// The settings and the accounts work on this computer only: from a caller
// on the network, whatever its scope, every call is refused before its
// body is read or a file written, and the refusal is audited once.
func TestSettingsRefusedFromTheNetwork(t *testing.T) {
	r := newRig(t)
	twoAccounts(t)
	login := &fakeLogin{}
	r.a.Login = login
	os.WriteFile(r.a.Config, []byte(`{"term":"tmux"}`), 0o600)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	config, _ := os.ReadFile(r.a.Config)
	accountsFile, _ := os.ReadFile(paths.Config())
	for _, scope := range []access.Scope{access.Admin, access.View} {
		netCaller := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(scope, access.Network)
		r.a.Caller = func(*http.Request) access.Caller { return netCaller }
		before := len(auditLines(t, audit))
		for _, c := range settingsCalls {
			code, out := r.do(t, c.method, c.path, c.body)
			want := "this works on this computer only"
			if scope == access.View {
				want = "desk-panel may view, this needs admin"
			}
			if code != http.StatusForbidden || out["error"] != want {
				t.Errorf("%s %s as %s: %d %v", c.method, c.path, scope, code, out)
			}
		}
		lines := auditLines(t, audit)[before:]
		if len(lines) != len(settingsCalls) {
			t.Fatalf("%s: %d audit lines for %d refusals: %+v", scope, len(lines), len(settingsCalls), lines)
		}
		for i, l := range lines {
			if l.Device != "desk-panel" || l.Status != http.StatusForbidden || l.Detail == "" ||
				l.Action != settingsCalls[i].method+" "+settingsCalls[i].path {
				t.Errorf("line %d: %+v", i, l)
			}
		}
	}
	if got, _ := os.ReadFile(r.a.Config); string(got) != string(config) {
		t.Errorf("a refused patch wrote config.json:\n%s", got)
	}
	if got, _ := os.ReadFile(paths.Config()); string(got) != string(accountsFile) {
		t.Errorf("a refused account call wrote config.json:\n%s", got)
	}
	if r.a.settings().stuck.get(r.a.readConfig) != 30 {
		t.Error("a refused patch changed stuck after")
	}
	// The same calls from this computer go through.
	r.a.Caller = func(*http.Request) access.Caller { return localAdmin }
	for i, want := range []int{200, 200, 204, 204} {
		if code, out := r.do(t, settingsCalls[i].method, settingsCalls[i].path, settingsCalls[i].body); code != want {
			t.Errorf("%s %s here: %d %v", settingsCalls[i].method, settingsCalls[i].path, code, out)
		}
	}
	if d := accounts.Default(); d.Name != "side" {
		t.Errorf("default account: %s", d.Name)
	}
}

// An Admin with no Caller has nobody asking: every call is refused.
func TestSettingsWithoutCallerRefused(t *testing.T) {
	r := newRig(t)
	r.a.Caller = nil
	for _, c := range settingsCalls {
		if code, out := r.do(t, c.method, c.path, c.body); code != http.StatusForbidden {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, out)
		}
	}
	if _, err := os.Stat(r.a.Config); !os.IsNotExist(err) {
		t.Errorf("config.json written: %v", err)
	}
}

// The listener writes the line of each command (server.Audited), so the
// bus writes none; a refused query's line is the bus's.
func TestSettingsAuditedOnce(t *testing.T) {
	r := newRig(t)
	twoAccounts(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	r.a.Audited = func(context.Context) bool { return true }
	for _, c := range settingsCalls[1:] {
		if code, _ := r.do(t, c.method, c.path, c.body); code >= 300 {
			t.Fatalf("%s %s: %d", c.method, c.path, code)
		}
	}
	if code, _ := r.do(t, "PATCH", "/admin/v1/settings", `{"updates":"weekly"}`); code != 400 {
		t.Fatalf("bad patch: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 0 {
		t.Fatalf("the bus wrote a line the listener writes: %+v", l)
	}
	r.a.Audited = func(context.Context) bool { return false } // the listener marks no GET
	r.a.Caller = func(*http.Request) access.Caller { return access.Caller{} }
	if code, _ := r.do(t, "GET", "/admin/v1/settings", ""); code != 403 {
		t.Fatalf("settings: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 1 || l[0].Status != 403 || l[0].Action != "GET /admin/v1/settings" {
		t.Fatalf("lines: %+v", l)
	}
	// Without the listener, the bus writes the line: the refusal in the
	// API's words, and the account the path names.
	r.a.Audited = nil
	r.a.Caller = func(*http.Request) access.Caller { return localAdmin }
	if code, _ := r.do(t, "POST", "/admin/v1/accounts/nobody/default", ""); code != 404 {
		t.Fatalf("nobody: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 2 || l[1].Status != 404 || l[1].Detail != "no account called nobody" ||
		l[1].Action != "POST /admin/v1/accounts/nobody/default" || l[1].Device != "local" {
		t.Fatalf("lines: %+v", l)
	}
}

// Everything on the management API's bus needs admin and works on this
// computer only.
func TestAdminBusLocalOnly(t *testing.T) {
	r := newRig(t)
	msgs := r.a.queries().Messages()
	names := map[string]bool{}
	for _, m := range msgs {
		names[m.Name()] = true
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s: needs %s on %s", m.Name(), m.Need(), m.Surface())
		}
	}
	for _, c := range settingsCalls {
		if !names[c.method+" "+c.path] && !names[c.method+" /admin/v1/accounts/{name}/"+filepath.Base(c.path)] {
			t.Errorf("%s %s is not on the bus", c.method, c.path)
		}
	}
}

// A patch writes config.json whole, in place of the old one, readable by
// this user only, and leaves nothing beside it.
func TestSettingsWriteWholeFile(t *testing.T) {
	r := newRig(t)
	dir := filepath.Join(r.dir, "conf")
	os.MkdirAll(dir, 0o700)
	r.a.Config = filepath.Join(dir, "config.json")
	os.WriteFile(r.a.Config, []byte(`{"term":"tmux","made-up":{"kept":true}}`), 0o644)
	if code, out := r.do(t, "PATCH", "/admin/v1/settings", `{"sound":true,"stuckAfterMinutes":45}`); code != 200 {
		t.Fatalf("patch: %d %v", code, out)
	}
	fi, err := os.Stat(r.a.Config)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config.json: %v %v", fi.Mode(), err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("left beside config.json: %v", ents)
	}
	b, _ := os.ReadFile(r.a.Config)
	if want := "{\n  \"made-up\": {\n    \"kept\": true\n  },\n  \"sound\": true,\n  \"stuckAfter\": 45,\n  \"term\": \"tmux\"\n}\n"; string(b) != want {
		t.Errorf("config.json:\n%s", b)
	}
}

// A change to the magic trick tells the screens, once; a refused one
// doesn't.
func TestSettingsMagicTellsTheScreens(t *testing.T) {
	r := newRig(t)
	told := 0
	r.a.MagicChanged = func() { told++ }
	if code, out := r.do(t, "PATCH", "/admin/v1/settings", `{"magic":{"on":false}}`); code != 200 || told != 1 {
		t.Fatalf("magic: %d %v, told %d", code, out, told)
	}
	if code, _ := r.do(t, "PATCH", "/admin/v1/settings", `{"magic":{"on":true,"giver":"nobody"}}`); code != 400 || told != 1 {
		t.Errorf("a refused magic trick: %d, told %d", code, told)
	}
}
