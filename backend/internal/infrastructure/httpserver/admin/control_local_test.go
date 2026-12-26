package admin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/service"
)

// The service controls, the update page and the Telegram bridges, one
// request each.
var controlCalls = []struct{ method, path, body string }{
	{"GET", "/admin/v1/update", ""},
	{"POST", "/admin/v1/update/check", ""},
	{"POST", "/admin/v1/update/apply", ""},
	{"POST", "/admin/v1/restart", ""},
	{"POST", "/admin/v1/cli", `{"installed":true}`},
	{"POST", "/admin/v1/open-data-folder", ""},
	{"GET", "/admin/v1/telegram", ""},
	{"POST", "/admin/v1/telegram", `{"op":"setup","token":"` + madeUpToken + `"}`},
}

const madeUpToken = "424242:made-up-bot-token"

// fakeBridges are the Telegram bridges: they record what reaches them, and
// refuse a setup the way the Bot API refuses a token.
type fakeBridges struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeBridges) List(bridge string, recent bool) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "list "+bridge+" "+map[bool]string{true: "recent", false: "-"}[recent])
	return map[string]any{"bridges": []map[string]any{{"id": "default", "on": true}}}
}

func (f *fakeBridges) Change(_ context.Context, body io.Reader) (any, error) {
	b, _ := io.ReadAll(body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "change")
	if strings.Contains(string(b), madeUpToken) {
		return nil, apperrors.Refuse(http.StatusBadRequest, "telegram getMe: 401 Unauthorized")
	}
	return map[string]any{"id": "default", "pairCode": "K7Q2M9XD"}, nil
}

func (f *fakeBridges) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ", ")
}

// controlRig is a test service with every part these pages reach faked:
// nothing here can restart, install, link or open anything on this
// computer.
func controlRig(t *testing.T) (*rig, *fakeLogin, *fakeBridges, *[]string) {
	r := newRig(t)
	login := &fakeLogin{registered: true}
	r.a.Login = login
	tg := &fakeBridges{}
	r.a.Telegram = tg
	r.h = r.a.Handler() // the Telegram routes are there only with bridges
	opened := &[]string{}
	r.a.Open = func(p string) error { *opened = append(*opened, p); return nil }
	r.a.CLIDir, r.a.Exe = filepath.Join(r.dir, "bin"), filepath.Join(r.dir, "agentctl")
	return r, login, tg, opened
}

// From a caller on the network, whatever its scope, every one is refused
// before anything runs or a body is read, and the refusal is audited once.
func TestControlRefusedFromTheNetwork(t *testing.T) {
	r, login, tg, opened := controlRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	u := r.a.Updater.(*fakeUpdater)
	for _, scope := range []access.Scope{access.Admin, access.Act} {
		netCaller := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(scope, access.Network)
		r.a.Caller = func(*http.Request) access.Caller { return netCaller }
		before := len(auditLines(t, audit))
		for _, c := range controlCalls {
			code, out := r.do(t, c.method, c.path, c.body)
			want := "this works on this computer only"
			if scope == access.Act {
				want = "desk-panel may act, this needs admin"
			}
			if code != http.StatusForbidden || out["error"] != want {
				t.Errorf("%s %s as %s: %d %v", c.method, c.path, scope, code, out)
			}
		}
		lines := auditLines(t, audit)[before:]
		if len(lines) != len(controlCalls) {
			t.Fatalf("%s: %d audit lines for %d refusals: %+v", scope, len(lines), len(controlCalls), lines)
		}
		for i, l := range lines {
			if l.Device != "desk-panel" || l.Status != http.StatusForbidden || l.Detail == "" ||
				l.Action != controlCalls[i].method+" "+controlCalls[i].path || strings.Contains(l.Detail, madeUpToken) {
				t.Errorf("line %d: %+v", i, l)
			}
		}
	}
	r.a.Wait()
	time.Sleep(500 * time.Millisecond) // past the restart's delay
	login.mu.Lock()
	installs := login.installs + login.uninstalls
	login.mu.Unlock()
	u.mu.Lock()
	ran := u.checks + u.downloads + u.apply
	u.mu.Unlock()
	if installs != 0 || ran != 0 || len(*opened) != 0 || tg.log() != "" || len(r.a.jobs.book().List()) != 0 {
		t.Errorf("a refused call ran: login %d, updater %d, opened %v, telegram %q", installs, ran, *opened, tg.log())
	}
	if _, err := os.Lstat(filepath.Join(r.a.CLIDir, "agentctl")); !os.IsNotExist(err) {
		t.Errorf("a refused call linked agentctl: %v", err)
	}
	// An Admin with no Caller has nobody asking: refused the same way.
	r.a.Caller = nil
	for _, c := range controlCalls {
		if code, _ := r.do(t, c.method, c.path, c.body); code != http.StatusForbidden {
			t.Errorf("%s %s without a caller: %d", c.method, c.path, code)
		}
	}
}

// The listener writes the line of each command (server.Audited), so the
// bus writes none. Without it, the bus writes one, in the API's words,
// and a token in a Telegram body is in neither the answer nor the line.
func TestControlAuditedOnce(t *testing.T) {
	r, _, _, _ := controlRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	r.a.Caller = func(*http.Request) access.Caller { return localAdmin }
	// A stand-in listener: it marks every call that changes something, as
	// server.Audited reads the mark from the request's context.
	r.a.Audited = func(ctx context.Context) bool { return ctx.Value(listenerMark{}) != nil }
	h := r.h
	r.h = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			req = req.WithContext(context.WithValue(req.Context(), listenerMark{}, true))
		}
		h.ServeHTTP(w, req)
	})
	r.a.Demo = true
	for _, c := range controlCalls {
		r.do(t, c.method, c.path, c.body)
	}
	r.h = h
	r.a.Wait()
	if l := auditLines(t, audit); len(l) != 0 {
		t.Fatalf("the bus wrote a line the listener writes: %+v", l)
	}
	r.a.Audited = nil
	code, out := r.do(t, "POST", "/admin/v1/telegram", `{"op":"setup","token":"`+madeUpToken+`"}`)
	if code != 400 || out["error"] != "telegram getMe: 401 Unauthorized" {
		t.Errorf("setup: %d %v", code, out)
	}
	if code, out := r.do(t, "POST", "/admin/v1/restart", ""); code != 409 || out["error"] != "demo mode: the service isn't restarted" {
		t.Errorf("restart in a demo: %d %v", code, out)
	}
	l := auditLines(t, audit)
	if len(l) != 2 || l[0].Action != "POST /admin/v1/telegram" || l[0].Status != 400 || l[0].Detail != "telegram getMe: 401 Unauthorized" ||
		l[1].Action != "POST /admin/v1/restart" || l[1].Status != 409 || l[1].Device != "local" {
		t.Fatalf("lines: %+v", l)
	}
	b, _ := os.ReadFile(audit)
	if strings.Contains(string(b), madeUpToken) {
		t.Errorf("the token is in the audit log:\n%s", b)
	}
}

type listenerMark struct{}

// Restart: only through what starts the service at login, after the
// answer; never in a demo, nor where the service isn't registered for this
// agentctl.
func TestRestartRoute(t *testing.T) {
	r, login, _, _ := controlRig(t)
	code, out := r.do(t, "POST", "/admin/v1/restart", "")
	if code != 202 || out["message"] != "The service restarts now. Agents keep running; boards reconnect in a few seconds." {
		t.Fatalf("restart: %d %v", code, out)
	}
	login.mu.Lock()
	early := login.installs
	login.mu.Unlock()
	if early != 0 {
		t.Error("restarted before the answer went out")
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		login.mu.Lock()
		n := login.installs
		login.mu.Unlock()
		if n > 0 {
			break
		}
	}
	login.mu.Lock()
	if login.installs != 1 || login.uninstalls != 0 {
		t.Errorf("installs %d, uninstalls %d", login.installs, login.uninstalls)
	}
	login.mu.Unlock()

	noted := &notedLogin{}
	r.a.Login = noted
	if code, out := r.do(t, "POST", "/admin/v1/restart", ""); code != 409 || !strings.HasPrefix(out["error"].(string), "the service isn't set to start at login") {
		t.Errorf("registered for another agentctl: %d %v", code, out)
	}
	r.a.Login = nil
	if code, out := r.do(t, "POST", "/admin/v1/restart", ""); code != 501 || out["error"] != "this platform has no service manager: stop agentctl serve and start it again" {
		t.Errorf("no service manager: %d %v", code, out)
	}
	time.Sleep(500 * time.Millisecond)
	if noted.installs != 0 {
		t.Error("a refused restart installed")
	}
}

// notedLogin is registered for another agentctl.
type notedLogin struct{ installs int }

func (l *notedLogin) Install(io.Writer) error   { l.installs++; return nil }
func (l *notedLogin) Uninstall(io.Writer) error { return nil }
func (l *notedLogin) Registration() service.Registration {
	return service.Registration{Kind: "launchd", Registered: true, Note: "registered for another agentctl"}
}

// The agentctl command and the data folder, as the page sees them.
func TestCLIAndFolderRoutes(t *testing.T) {
	r, _, _, opened := controlRig(t)
	t.Setenv("PATH", t.TempDir())
	link := filepath.Join(r.a.CLIDir, "agentctl")
	if code, out := r.do(t, "POST", "/admin/v1/cli", `{}`); code != 400 || out["error"] != `body must be {"installed": true|false}` {
		t.Errorf("no installed: %d %v", code, out)
	}
	code, out := r.do(t, "POST", "/admin/v1/cli", `{"installed":true}`)
	if to, _ := os.Readlink(link); code != 200 || to != r.a.Exe || out["installed"] != true || out["path"] != link || out["canChange"] != true {
		t.Errorf("install: %d %v %s", code, out, to)
	}
	if _, s := r.do(t, "GET", "/admin/v1/settings", ""); s["cli"].(map[string]any)["path"] != link {
		t.Errorf("settings cli: %v", s["cli"])
	}
	code, out = r.do(t, "POST", "/admin/v1/cli", `{"installed":false}`)
	if _, err := os.Lstat(link); code != 200 || out["installed"] != false || !os.IsNotExist(err) {
		t.Errorf("remove: %d %v %v", code, out, err)
	}
	os.WriteFile(link, []byte("a script"), 0o755)
	if code, out := r.do(t, "POST", "/admin/v1/cli", `{"installed":true}`); code != 409 || out["error"] != link+" is already there and isn't this agentctl: remove it first" {
		t.Errorf("over a file: %d %v", code, out)
	}
	r.a.Exe = ""
	if code, out := r.do(t, "POST", "/admin/v1/cli", `{"installed":true}`); code != 501 || out["error"] != "the installer put agentctl in place; it can't be changed from here" {
		t.Errorf("no exe: %d %v", code, out)
	}

	if code, _ := r.do(t, "POST", "/admin/v1/open-data-folder", ""); code != 204 || len(*opened) != 1 || (*opened)[0] != r.a.DataDir {
		t.Errorf("open: %d %v", code, *opened)
	}
	r.a.Open = func(string) error { return errors.New("no file manager") }
	if code, out := r.do(t, "POST", "/admin/v1/open-data-folder", ""); code != 500 || out["error"] != "no file manager" {
		t.Errorf("open failed: %d %v", code, out)
	}
	r.a.Open = nil
	if code, out := r.do(t, "POST", "/admin/v1/open-data-folder", ""); code != 501 || out["error"] != "can't open folders here: the log is "+r.a.LogFile {
		t.Errorf("no opener: %d %v", code, out)
	}
}

// The update page without an updater, and the routes' statuses.
func TestUpdateRoutes(t *testing.T) {
	r := newRig(t)
	code, out := r.do(t, "GET", "/admin/v1/update", "")
	if code != 200 || out["state"] != updaterule.StateNone || out["mode"] != "notify" || out["releaseKey"] != true || out["checked"] != nil {
		t.Errorf("page: %d %v", code, out)
	}
	fw := r.a.Firmware
	r.a.Firmware = nil // no release key to check a download with
	if code, out = r.do(t, "GET", "/admin/v1/update", ""); code != 200 || out["releaseKey"] != false {
		t.Errorf("no release key: %d %v", code, out)
	}
	r.a.Firmware = fw
	r.a.Updater = nil
	code, out = r.do(t, "GET", "/admin/v1/update", "")
	if code != 200 || out["state"] != updaterule.StateDisabled || out["current"] != "0.1.0" || out["install"] != "app" ||
		out["message"] != "This service can't update itself." {
		t.Errorf("no updater: %d %v", code, out)
	}
	for _, p := range []string{"/admin/v1/update/check", "/admin/v1/update/apply"} {
		if code, out := r.do(t, "POST", p, ""); code != 501 || out["error"] != "this service can't update itself" {
			t.Errorf("%s: %d %v", p, code, out)
		}
	}
	if _, s := r.do(t, "GET", "/admin/v1/system", ""); s["update"].(map[string]any)["state"] != updaterule.StateDisabled {
		t.Errorf("system: %v", s["update"])
	}
}

// The Telegram routes hand their query and body to the bridges, and are
// not there without them.
func TestTelegramRoutes(t *testing.T) {
	r, _, tg, _ := controlRig(t)
	code, out := r.do(t, "GET", "/admin/v1/telegram?bridge=default&recent=1", "")
	if code != 200 || len(out["bridges"].([]any)) != 1 {
		t.Errorf("list: %d %v", code, out)
	}
	r.do(t, "GET", "/admin/v1/telegram", "")
	code, out = r.do(t, "POST", "/admin/v1/telegram", `{"op":"pair"}`)
	if code != 200 || out["pairCode"] != "K7Q2M9XD" {
		t.Errorf("pair: %d %v", code, out)
	}
	if got := tg.log(); got != "list default recent, list  -, change" {
		t.Errorf("calls: %q", got)
	}
	r.a.Telegram = nil
	r.h = r.a.Handler()
	if code, out := r.do(t, "GET", "/admin/v1/telegram", ""); code != 404 || out["error"] != "no such call: see docs/protocol.md, Management API" {
		t.Errorf("no bridges: %d %v", code, out)
	}
}
