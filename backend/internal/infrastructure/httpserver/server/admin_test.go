package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// adminProbe stands in for the management API and records every call that
// reaches it.
type adminProbe struct{ calls []string }

func (p *adminProbe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.calls = append(p.calls, r.Method+" "+r.URL.Path)
	w.WriteHeader(http.StatusOK)
}

// The management API is never served on the network listener, whatever the
// device's scope: not to a paired panel, not to an admin device, not to a
// revoked one, not without a certificate.
func TestAdminNeverOnNetwork(t *testing.T) {
	s, _ := newTestServer()
	probe := &adminProbe{}
	s.Admin = probe
	// With a node, so the machines routes are there to find (they answer on
	// this computer: checked at the end).
	s.Node = &node.Manager{Name: "studio", Version: "0.6.0", CA: s.CA, Devices: s.Devices, Audit: s.Audit,
		Path: filepath.Join(t.TempDir(), "machines.json"), DevicePort: "7341"}
	h := s.DeviceHandler()
	paths := []string{"/admin/v1/system", "/admin/v1/settings", "/admin/v1/ports/cu.x/flash", "/admin/v1/devices/panel/scope",
		"/admin/v1/update/apply", "/admin/v1/events", "/admin/v1/diagnostics", "/v1/../admin/v1/system", "/v1/admin/v1/system",
		"/admin/v1/bluetooth", "/admin/v1/bluetooth/scan", "/admin/v1/bluetooth/boards", "/admin/v1/bluetooth/boards/6B1F2C3D-0000-4000-8000-0000000000A1/add",
		"/admin/v1/devices/panel/uplink", "/admin/v1/devices/panel/firmware-file", "/admin/v1/devices/panel/install-file",
		"/admin/v1/ports/cu.x/firmware-file", "/admin/v1/ports/cu.x/install-file",
		"/admin/v1/firmware/builds", "/admin/v1/firmware/builds/made-up-board/0.2.0-dev.7",
		"/admin/v1/machines", "/admin/v1/machines/check", "/admin/v1/machines/join", "/admin/v1/machines/invite", "/admin/v1/outbox"}
	for _, dev := range []string{"", "viewer", "panel", "boss", "gone"} {
		hdr := map[string]string{}
		ps := paths
		if dev != "" {
			hdr["Device"] = dev
		}
		if dev == "" || dev == "gone" {
			ps = paths[:2] // refused before routing (and slowed down): two are enough
		}
		for _, p := range ps {
			for _, m := range []string{"GET", "POST", "PATCH", "DELETE"} {
				w := do(h, m, p, `{"board":"x"}`, hdr)
				if loc := w.Header().Get("Location"); w.Code >= 300 && w.Code < 400 {
					w = do(h, m, loc, `{"board":"x"}`, hdr) // a cleaned path: follow it once
				}
				if w.Code < 400 {
					t.Errorf("%s %s as %q: %d", m, p, dev, w.Code)
				}
			}
		}
	}
	if len(probe.calls) != 0 {
		t.Fatalf("the management API answered on the network listener: %v", probe.calls)
	}
	// The machines routes are real on this computer, so the refusals above
	// came from the network listener, not from a route that isn't there.
	if w := do(s.UnixHandler(nil), "GET", "/admin/v1/machines", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":true`) {
		t.Errorf("GET /admin/v1/machines on the unix socket: %d %s", w.Code, w.Body)
	}
}

// fileCalls take a firmware file picked on this computer, or a build made
// on it (agentctl firmware add).
var fileCalls = []string{"/admin/v1/devices/panel/firmware-file", "/admin/v1/devices/panel/install-file",
	"/admin/v1/ports/cu.usbmodem1101/firmware-file", "/admin/v1/ports/cu.usbmodem1101/install-file",
	"/admin/v1/firmware/builds"}

// A firmware file sent to the network listener never reaches the management
// API, not even from a device with the admin scope: installing a file is for
// this computer only (the unix socket, the loopback dashboard).
func TestFirmwareFileNotOnNetwork(t *testing.T) {
	s, _ := newTestServer()
	probe := &adminProbe{}
	s.Admin = probe
	img := "\xe9\x01" + strings.Repeat("\x00", 4094)
	for _, dev := range []string{"panel", "boss"} {
		for _, p := range fileCalls {
			w := do(s.DeviceHandler(), "POST", p, img, map[string]string{"Device": dev, "Content-Type": "application/octet-stream", "X-File-Name": "firmware.bin"})
			if w.Code < 400 {
				t.Errorf("POST %s as %s: %d", p, dev, w.Code)
			}
		}
	}
	if len(probe.calls) != 0 {
		t.Fatalf("a firmware file reached the management API on the network listener: %v", probe.calls)
	}
	// On this computer it does, behind the dashboard's session and Origin.
	web := s.LocalHandler()
	for _, p := range fileCalls {
		hdr := map[string]string{"Cookie": webCookie, "Content-Type": "application/octet-stream"}
		if c := do(web, "POST", p, img, hdr).Code; c != 403 {
			t.Errorf("%s without the dashboard's Origin: %d", p, c)
		}
		hdr["Origin"] = "http://127.0.0.1:7340"
		if c := do(web, "POST", p, img, hdr).Code; c != 200 {
			t.Errorf("%s from the dashboard: %d", p, c)
		}
		if c := do(web, "POST", p, img, map[string]string{"Origin": "http://127.0.0.1:7340"}).Code; c != 401 {
			t.Errorf("%s without the session: %d", p, c)
		}
	}
	if len(probe.calls) != len(fileCalls) {
		t.Errorf("calls: %v", probe.calls)
	}
}

func TestAdminOnSocketAndDashboard(t *testing.T) {
	s, _ := newTestServer()
	probe := &adminProbe{}
	s.Admin = probe
	if c := do(s.UnixHandler(nil), "GET", "/admin/v1/system", "", nil).Code; c != 200 {
		t.Errorf("unix socket: %d", c)
	}
	web := s.LocalHandler()
	if c := do(web, "GET", "/admin/v1/system", "", nil).Code; c != 401 {
		t.Errorf("dashboard without a session: %d", c)
	}
	cookie := map[string]string{"Cookie": webCookie}
	if c := do(web, "GET", "/admin/v1/system", "", cookie).Code; c != 200 {
		t.Errorf("dashboard with the session: %d", c)
	}
	if c := do(web, "PATCH", "/admin/v1/settings", "{}", cookie).Code; c != 403 {
		t.Errorf("a write without the dashboard's Origin: %d", c)
	}
	cookie["Origin"] = "http://127.0.0.1:7340"
	if c := do(web, "PATCH", "/admin/v1/settings", "{}", cookie).Code; c != 200 {
		t.Errorf("a write from the dashboard: %d", c)
	}
	if c := do(web, "GET", "/admin/v1/system", "", map[string]string{"Host": "attacker.example", "Cookie": webCookie}).Code; c != http.StatusMisdirectedRequest {
		t.Errorf("another host name (DNS rebinding): %d", c)
	}
	if len(probe.calls) != 3 {
		t.Errorf("calls: %v", probe.calls)
	}
	// Without a management API: a plain 404 behind the session.
	s.Admin = nil
	if c := do(s.LocalHandler(), "GET", "/admin/v1/system", "", map[string]string{"Cookie": webCookie}).Code; c != 404 {
		t.Errorf("no admin: %d", c)
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"":                             "/",
		"/":                            "/",
		"/settings":                    "/settings",
		"/settings#boards":             "/settings#boards",
		"/settings?x=1":                "/settings?x=1",
		"settings":                     "/",
		"//evil.example":               "/",
		"//evil.example/x":             "/",
		"/\\evil.example":              "/",
		"\\\\evil.example":             "/",
		"https://evil.example/":        "/",
		"http:/evil.example":           "/",
		"javascript:alert(1)":          "/",
		"/%0d%0aSet-Cookie:x=1":        "/%0d%0aSet-Cookie:x=1", // stays encoded: a path on this dashboard
		"/a\r\nSet-Cookie: x=1":        "/",
		"/\tsettings":                  "/",
		"/" + strings.Repeat("a", 600): "/",
	} {
		if got := httpserver.SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoginNext(t *testing.T) {
	s, _ := newTestServer()
	web := s.LocalHandler()
	for next, want := range map[string]string{
		"%2Fsettings":           "/settings",
		"%2F%2Fevil.example":    "/",
		"https%3A%2F%2Fevil.ex": "/",
		"%2F%5Cevil.example":    "/",
		"":                      "/",
	} {
		raw, _ := url.QueryUnescape(next)
		body, _ := json.Marshal(map[string]string{"code": handlersOf(s).logins.Issue(), "next": raw})
		w := do(web, "POST", "/session", string(body), map[string]string{"Origin": "http://127.0.0.1:7340"})
		var ans struct{ Next string }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ans) != nil || ans.Next != want {
			t.Errorf("next=%s: %d %q, want %q", next, w.Code, ans.Next, want)
		}
		if !strings.Contains(w.Header().Get("Set-Cookie"), httpserver.SessionCookie("127.0.0.1:7340")) {
			t.Errorf("next=%s: no session cookie", next)
		}
	}
	// A wrong code starts nothing, and still says where the page goes: only ever on the dashboard.
	w := do(web, "POST", "/session", `{"code":"used","next":"//evil.example"}`, map[string]string{"Origin": "http://127.0.0.1:7340"})
	if w.Code != 401 || !strings.Contains(w.Body.String(), `"next":"/"`) || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("a wrong code: %d %s", w.Code, w.Body)
	}
}

// Approving or denying a Telegram chat is only ever done on this computer:
// the bridges' handler is on the unix socket and behind the dashboard's
// session, never on the network listener, and no MCP tool reaches it, so
// an agent told by a message to approve a chat can't.
func TestTelegramApprovalNeverOnNetwork(t *testing.T) {
	s, _ := newTestServer()
	probe := &adminProbe{}
	s.Admin, s.Telegram = probe, probe
	h := s.DeviceHandler()
	for _, dev := range []string{"viewer", "panel", "boss"} {
		for _, p := range []string{"/admin/v1/telegram", "/local/telegram", "/v1/telegram", "/v1/../local/telegram"} {
			for _, body := range []string{`{"op":"approve"}`, `{"op":"deny"}`} {
				w := do(h, "POST", p, body, map[string]string{"Device": dev})
				if loc := w.Header().Get("Location"); w.Code >= 300 && w.Code < 400 {
					w = do(h, "POST", loc, body, map[string]string{"Device": dev})
				}
				if w.Code < 400 {
					t.Errorf("POST %s as %q: %d", p, dev, w.Code)
				}
			}
		}
	}
	if len(probe.calls) != 0 {
		t.Fatalf("the network listener reached the Telegram handler: %v", probe.calls)
	}
	for _, tool := range mcpTools {
		if n := strings.ToLower(tool.Name + " " + tool.Title); strings.Contains(n, "telegram") || strings.Contains(n, "approve") || strings.Contains(n, "chat") {
			t.Errorf("an MCP tool could act on chats: %s", tool.Name)
		}
	}
}

type fixedNotices []model.Notice

func (n fixedNotices) Notices() []model.Notice { return n }

// /v1/state carries what needs you outside an agent as counts, to every
// screen: the dashboard, the unix socket and a paired device alike.
func TestStateNotices(t *testing.T) {
	s, _ := newTestServer()
	since := time.Date(2026, 12, 4, 9, 12, 0, 0, time.UTC)
	s.DeckModel().Notices = fixedNotices{{Kind: model.NoticeTelegramApproval, Count: 1, Since: since}}
	want := `"notices":[{"kind":"telegram_approval","count":1,"since":"2026-12-04T09:12:00Z"}]`
	if w := do(s.DeviceHandler(), "GET", "/v1/state", "", map[string]string{"Device": "viewer"}); w.Code != 200 || !strings.Contains(w.Body.String(), want) {
		t.Errorf("device: %d %s", w.Code, w.Body.String())
	}
	if w := do(s.UnixHandler(nil), "GET", "/v1/state", "", nil); !strings.Contains(w.Body.String(), want) {
		t.Errorf("socket: %s", w.Body.String())
	}
	s.DeckModel().Notices = fixedNotices{}
	if w := do(s.UnixHandler(nil), "GET", "/v1/state", "", nil); strings.Contains(w.Body.String(), "notices") {
		t.Errorf("nothing waits: %s", w.Body.String())
	}
}
