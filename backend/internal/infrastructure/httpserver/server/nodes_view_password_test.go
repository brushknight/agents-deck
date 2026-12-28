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
	if w := post(t, h, "/admin/v1/machines/view-password/clear", ``); w.Code != http.StatusOK {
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
