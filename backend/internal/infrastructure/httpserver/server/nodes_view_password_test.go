package server

// This machine's view password: set and cleared on this computer only
// (/local on the unix socket, /admin/v1 for the Machines page), never from
// the network.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
)

const viewPassword = "correct horse battery"

type viewStatus struct {
	ViewPassword *struct {
		Set   bool   `json:"set"`
		Since string `json:"since"`
	} `json:"viewPassword"`
}

func auditLog(t *testing.T, d *deck) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(d.dir, "audit.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestViewPasswordSetAndClearedLocally(t *testing.T) {
	d := newDeck(t, "garage")
	d.s.Admin = &adminProbe{}
	h := d.s.UnixHandler(nil)

	var st viewStatus
	if code := getJSON(t, h, "/local/machines", &st); code != http.StatusOK || st.ViewPassword == nil || st.ViewPassword.Set {
		t.Fatalf("a new machine: %d %+v", code, st.ViewPassword)
	}
	for body, want := range map[string]int{
		`{"password":"short"}`: http.StatusBadRequest,
		`{}`:                   http.StatusBadRequest,
		`not json`:             http.StatusBadRequest,
	} {
		if w := post(t, h, "/local/machines/view-password", body); w.Code != want {
			t.Errorf("POST %s: %d %s, want %d", body, w.Code, w.Body, want)
		}
	}
	if getJSON(t, h, "/local/machines", &st); st.ViewPassword.Set {
		t.Fatal("a refused password was set")
	}
	w := post(t, h, "/local/machines/view-password", `{"password":"`+viewPassword+`"}`)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), viewPassword) {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if getJSON(t, h, "/admin/v1/machines", &st); !st.ViewPassword.Set || st.ViewPassword.Since == "" {
		t.Fatalf("after set: %+v", st.ViewPassword)
	}
	// On disk: a verifier, owner-only, without the password. In the audit
	// log: who set it, and not the password.
	raw, err := os.ReadFile(filepath.Join(d.dir, "view-password.json"))
	if err != nil || strings.Contains(string(raw), viewPassword) {
		t.Fatalf("view-password.json: %v %s", err, raw)
	}
	if fi, _ := os.Stat(filepath.Join(d.dir, "view-password.json")); fi.Mode().Perm() != 0o600 {
		t.Errorf("view-password.json is %v", fi.Mode().Perm())
	}
	log := auditLog(t, d)
	if !strings.Contains(log, `"action":"view-password set"`) || strings.Contains(log, viewPassword) {
		t.Fatalf("audit log: %s", log)
	}
	// The Machines page's route is the same handler.
	if w := post(t, h, "/admin/v1/machines/view-password/clear", `{"current":"`+viewPassword+`"}`); w.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	if getJSON(t, h, "/local/machines", &st); st.ViewPassword.Set {
		t.Fatal("still set after clear")
	}
	if !strings.Contains(auditLog(t, d), `"action":"view-password clear"`) {
		t.Fatal("clearing left no audit line")
	}
	// A machine that keeps no view password says so.
	d.s.Node.Views = nil
	if w := post(t, h, "/local/machines/view-password", `{"password":"`+viewPassword+`"}`); w.Code != http.StatusNotImplemented {
		t.Fatalf("without a view service: %d %s", w.Code, w.Body)
	}
	var none viewStatus
	if getJSON(t, h, "/local/machines", &none); none.ViewPassword != nil {
		t.Fatal("viewPassword without a view service")
	}
}

// VA-11 of the security review, on the routes. One POST on the unix
// socket used to replace the password, with no question asked: any program
// on the machine could, and so could an agent a member prompts from its
// own machine. Now a password that is set is changed or cleared only with
// that password, on both prefixes.
func TestViewPasswordChangeNeedsTheCurrentOne(t *testing.T) {
	d := newDeck(t, "garage")
	d.s.Admin = &adminProbe{}
	h := d.s.UnixHandler(nil)
	if w := post(t, h, "/local/machines/view-password", `{"password":"`+viewPassword+`"}`); w.Code != http.StatusOK {
		t.Fatalf("the first password: %d %s", w.Code, w.Body)
	}
	kept, err := os.ReadFile(filepath.Join(d.dir, "view-password.json"))
	if err != nil {
		t.Fatal(err)
	}
	const chosen = "chosen on another machine"
	for _, prefix := range []string{"/local", "/admin/v1"} {
		for path, bodies := range map[string][]string{
			"/machines/view-password": {`{"password":"` + chosen + `"}`, `{"password":"` + chosen + `","current":""}`,
				`{"password":"` + chosen + `","current":"not the password!"}`, `{"password":"` + chosen + `","current":"` + chosen + `"}`},
			"/machines/view-password/clear": {``, `{}`, `{"current":"not the password!"}`},
		} {
			for _, body := range bodies {
				w := post(t, h, prefix+path, body)
				if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "current") {
					t.Errorf("POST %s%s %s: %d %s, want 403", prefix, path, body, w.Code, w.Body)
				}
			}
		}
	}
	if now, _ := os.ReadFile(filepath.Join(d.dir, "view-password.json")); string(now) != string(kept) {
		t.Fatal("a refused call changed view-password.json")
	}
	log := auditLog(t, d)
	if !strings.Contains(log, `"action":"view-password set","status":403,"detail":"refused: not the current password"`) ||
		!strings.Contains(log, `"action":"view-password clear","status":403`) || strings.Contains(log, chosen) {
		t.Fatalf("audit log: %s", log)
	}
	// With the current one, a change and then a clear.
	if w := post(t, h, "/local/machines/view-password", `{"password":"`+chosen+`","current":"`+viewPassword+`"}`); w.Code != http.StatusOK {
		t.Fatalf("a change with the current password: %d %s", w.Code, w.Body)
	}
	if w := post(t, h, "/local/machines/view-password/clear", `{"current":"`+viewPassword+`"}`); w.Code != http.StatusForbidden {
		t.Fatalf("a clear with the old password: %d %s", w.Code, w.Body)
	}
	if w := post(t, h, "/local/machines/view-password/clear", `{"current":"`+chosen+`"}`); w.Code != http.StatusOK {
		t.Fatalf("a clear with the current password: %d %s", w.Code, w.Body)
	}
}

// The forgotten password: a reset asks nothing, and is loud. Its own audit
// line, "reset" in the status for a day, and a line in agentctl doctor
// (workspaceProblems).
func TestViewPasswordResetIsLoud(t *testing.T) {
	d := newDeck(t, "garage")
	d.s.Admin = &adminProbe{}
	h := d.s.UnixHandler(nil)
	if w := post(t, h, "/local/machines/view-password", `{"password":"`+viewPassword+`"}`); w.Code != http.StatusOK {
		t.Fatalf("the first password: %d %s", w.Code, w.Body)
	}
	if f := d.s.Node.WorkspaceFacts(); !f.View.Reset.IsZero() || f.View.First.IsZero() || f.View.FirstBy != "local" {
		t.Fatalf("a first password is no reset, and is said: %+v", f.View)
	}
	if p := diagnostics.WorkspaceProblemsOf(d.s.Node.WorkspaceFacts()); len(p) != 1 || !strings.Contains(p[0].Detail, "viewing was turned on") {
		t.Fatalf("agentctl doctor after a first password: %+v", p)
	}
	for body, want := range map[string]int{`{}`: http.StatusBadRequest, `{"password":"short"}`: http.StatusBadRequest} {
		if w := post(t, h, "/local/machines/view-password/reset", body); w.Code != want {
			t.Errorf("reset %s: %d %s, want %d", body, w.Code, w.Body, want)
		}
	}
	const fresh = "set without the old one"
	w := post(t, h, "/local/machines/view-password/reset", `{"password":"`+fresh+`"}`)
	var st struct {
		Set     bool
		Reset   time.Time
		ResetBy string
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &st) != nil || !st.Set || st.Reset.IsZero() || st.ResetBy != "local" {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	log := auditLog(t, d)
	if !strings.Contains(log, `"device":"local","action":"view-password reset","status":200,"detail":"without the current password`) || strings.Contains(log, fresh) {
		t.Fatalf("audit log: %s", log)
	}
	f := d.s.Node.WorkspaceFacts()
	if f.View.Reset.IsZero() || f.View.ResetBy != "local" {
		t.Fatalf("the facts for agentctl doctor: %+v", f.View)
	}
	problems := diagnostics.WorkspaceProblemsOf(f)
	if len(problems) != 2 || !strings.Contains(problems[1].Detail, "view password was reset") || !strings.Contains(problems[1].Detail, "without the old one") {
		t.Fatalf("agentctl doctor: %+v", problems)
	}
	// The old password is gone; the new one is the current one.
	if w := post(t, h, "/local/machines/view-password/clear", `{"current":"`+viewPassword+`"}`); w.Code != http.StatusForbidden {
		t.Fatalf("a clear with the password from before the reset: %d", w.Code)
	}
	if w := post(t, h, "/local/machines/view-password/clear", `{"current":"`+fresh+`"}`); w.Code != http.StatusOK {
		t.Fatalf("a clear with the new password: %d %s", w.Code, w.Body)
	}

	// R-3 of the recheck: reset, clear, set. Three calls on the unix
	// socket took the mark away. It stays now: in the status, with and
	// without a password, and in agentctl doctor.
	said := func(when string) {
		t.Helper()
		var m struct {
			ViewPassword struct {
				Set     bool
				Reset   time.Time
				ResetBy string
			} `json:"viewPassword"`
		}
		getJSON(t, h, "/local/machines", &m)
		if m.ViewPassword.Reset.IsZero() || m.ViewPassword.ResetBy != "local" {
			t.Fatalf("%s: the status doesn't say reset: %+v", when, m.ViewPassword)
		}
		found := false
		for _, p := range diagnostics.WorkspaceProblemsOf(d.s.Node.WorkspaceFacts()) {
			found = found || strings.Contains(p.Detail, "view password was reset")
		}
		if !found {
			t.Fatalf("%s: agentctl doctor doesn't say reset", when)
		}
	}
	said("after the clear")
	if w := post(t, h, "/local/machines/view-password", `{"password":"`+fresh+`"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reset"`) {
		t.Fatalf("set after the clear: %d %s", w.Code, w.Body)
	}
	said("after reset, clear, set")
}

// Another machine of the workspace, with its certificate, can't set or
// clear this machine's view password: the network listener serves neither
// route.
func TestViewPasswordNotOnTheNetwork(t *testing.T) {
	a, b := newDeck(t, "garage"), newDeck(t, "studio")
	a.s.Admin = &adminProbe{}
	join(t, a, b, a.addr)
	x, ok := b.s.Node.Get("garage")
	if !ok {
		t.Fatal("studio doesn't know garage")
	}
	client, err := b.s.Node.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"password": viewPassword})
	for _, path := range []string{"/local/machines/view-password", "/admin/v1/machines/view-password",
		"/local/machines/view-password/clear", "/admin/v1/machines/view-password/clear",
		"/local/machines/view-password/reset", "/admin/v1/machines/view-password/reset", "/node/v1/machines/view-password/reset",
		"/node/v1/machines/view-password", "/v1/machines/view-password"} {
		resp, err := client.Post("https://"+a.addr+path, "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Errorf("POST %s from another machine: %d", path, resp.StatusCode)
		}
	}
	if a.s.Node.Views.Status().Set {
		t.Fatal("another machine set this machine's view password")
	}
}
