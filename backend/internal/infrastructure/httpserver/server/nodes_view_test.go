package server

// Viewing another machine, the side that is viewed: the checks on
// /node/v1/view, the lock after wrong passwords, and what ends a view.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// nodePost sends body to path on to's listener with the certificate from
// holds there, and decodes the answer into out, whatever its status.
func nodePost(t *testing.T, from, to *deck, path string, body, out any) int {
	t.Helper()
	x, ok := from.s.Node.Get(to.s.Node.Name)
	if !ok {
		t.Fatalf("%s doesn't know %s", from.s.Node.Name, to.s.Node.Name)
	}
	client, err := from.s.Node.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(body)
	resp, err := client.Post("https://"+to.addr+path, "application/json", bytes.NewReader(b))
	if err != nil {
		return 0 // the TLS handshake refused it
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("POST %s: %v: %s", path, err, raw)
		}
	}
	return resp.StatusCode
}

type viewStartAnswer struct {
	ID     string `json:"id"`
	Salt   []byte `json:"salt"`
	Iter   int    `json:"iter"`
	Nonce  []byte `json:"nonce"`
	Reason string `json:"reason"`
	Error  string `json:"error"`
	All    bool   `json:"all"`
}

type viewOpenAnswer struct {
	Session    string    `json:"session"`
	Idle       int       `json:"idle"`
	Expires    time.Time `json:"expires"`
	Signature  []byte    `json:"signature"`
	Left       int       `json:"left"`
	RetryAfter int       `json:"retryAfter"`
	All        bool      `json:"all"`
	Why        string    `json:"why"`
	Error      string    `json:"error"`
}

// tryView is the viewing machine's side by hand: a check started on to,
// the proof made from pw, and the view opened.
func tryView(t *testing.T, from, to *deck, pw string) (int, viewOpenAnswer) {
	t.Helper()
	mine := bytes.Repeat([]byte{9}, viewpass.NonceBytes)
	var c viewStartAnswer
	if code := nodePost(t, from, to, "/node/v1/view/start", map[string]any{"nonce": mine}, &c); code != http.StatusOK {
		return code, viewOpenAnswer{Error: c.Error, Why: c.Reason, All: c.All}
	}
	x, _ := from.s.Node.Get(to.s.Node.Name)
	proof, expect, err := viewpass.Proof(pw, viewpass.Exchange{Viewer: from.s.Node.Name, ViewerCA: from.s.CA.Fingerprint(),
		Target: to.s.Node.Name, TargetCA: x.CAFingerprint, ViewerNonce: mine, TargetNonce: c.Nonce, Salt: c.Salt, Iter: c.Iter})
	if err != nil {
		t.Fatal(err)
	}
	var o viewOpenAnswer
	code := nodePost(t, from, to, "/node/v1/view/open", map[string]any{"id": c.ID, "proof": proof, "by": "web"}, &o)
	if code == http.StatusOK && !viewpass.Signed(expect, o.Signature) {
		t.Fatal("the viewed machine's signature doesn't check")
	}
	return code, o
}

func viewPair(t *testing.T) (garage, studio *deck) {
	t.Helper()
	garage, studio = newDeck(t, "garage"), newDeck(t, "studio")
	join(t, garage, studio, garage.addr)
	return garage, studio
}

func TestViewIsOffWithoutAPassword(t *testing.T) {
	garage, studio := viewPair(t)
	code, o := tryView(t, studio, garage, viewPassword)
	if code != http.StatusForbidden || o.Why != "off" || !strings.Contains(o.Error, "viewing is off on garage") {
		t.Fatalf("a view of a machine without a password: %d %+v", code, o)
	}
	if strings.Contains(auditLog(t, garage), "view-") {
		t.Error("a refusal with viewing off is in the audit log")
	}
	// The hello says so, and says when it changes.
	hello := func() *bool {
		x, _ := studio.s.Node.Get("garage")
		c, err := studio.s.Node.Client(x)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Get("https://" + garage.addr + "/node/v1/hello")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var h struct {
			View *bool `json:"view"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
			t.Fatal(err)
		}
		return h.View
	}
	if v := hello(); v == nil || *v {
		t.Fatalf("hello without a password: %v", v)
	}
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	if v := hello(); v == nil || !*v {
		t.Fatalf("hello with a password: %v", v)
	}
}

func TestViewOpensWithThePasswordOverTheLink(t *testing.T) {
	garage, studio := viewPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	code, o := tryView(t, studio, garage, viewPassword)
	if code != http.StatusOK || o.Session == "" || o.Idle != int(viewpass.IdleTime.Seconds()) ||
		time.Until(o.Expires) > viewpass.MaxLife || time.Until(o.Expires) < viewpass.MaxLife-time.Minute {
		t.Fatalf("open: %d %+v", code, o)
	}
	// This machine's owner sees who views it.
	h := garage.s.UnixHandler(nil)
	var views struct {
		Views []struct {
			Viewer, By string
		} `json:"views"`
		Locked []struct{ Viewer string } `json:"locked"`
	}
	if c := getJSON(t, h, "/local/machines/views", &views); c != http.StatusOK || len(views.Views) != 1 ||
		views.Views[0].Viewer != "studio" || views.Views[0].By != "web@studio" || len(views.Locked) != 0 {
		t.Fatalf("views: %d %+v", c, views)
	}
	// The viewing machine leaves.
	if c := nodePost(t, studio, garage, "/node/v1/view/close", map[string]string{"session": o.Session}, nil); c != http.StatusNoContent {
		t.Fatalf("close: %d", c)
	}
	if c := nodePost(t, studio, garage, "/node/v1/view/close", map[string]string{"session": o.Session}, nil); c != http.StatusNoContent {
		t.Fatalf("close twice: %d", c)
	}
	if getJSON(t, h, "/local/machines/views", &views); len(views.Views) != 0 {
		t.Fatalf("after leaving: %+v", views)
	}
	// The owner ends a view.
	if code, _ := tryView(t, studio, garage, viewPassword); code != http.StatusOK {
		t.Fatalf("open again: %d", code)
	}
	if w := post(t, h, "/local/machines/views/end", `{"name":"studio"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ended":1`) {
		t.Fatalf("end: %d %s", w.Code, w.Body)
	}
	if w := post(t, h, "/local/machines/views/end", ``); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ended":0`) {
		t.Fatalf("end with none open: %d %s", w.Code, w.Body)
	}
	log := auditLog(t, garage)
	for _, want := range []string{
		`"device":"studio","action":"view-open","status":200,"detail":"asked by web@studio"`,
		`"device":"studio","action":"view-close","status":200,"detail":"left, opened by web@studio"`,
		`"device":"studio","action":"view-close","status":200,"detail":"ended by the owner (local), opened by web@studio"`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log has no line %s:\n%s", want, log)
		}
	}
	if strings.Contains(log, viewPassword) || strings.Contains(log, o.Session) {
		t.Error("the audit log holds the password or a token")
	}
}

func TestViewWrongPasswordsLockTheMachineOut(t *testing.T) {
	garage, studio := viewPair(t)
	attic := newDeck(t, "attic")
	join(t, garage, attic, garage.addr)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	for left := viewpass.MaxTries - 1; left >= 1; left-- {
		code, o := tryView(t, studio, garage, "not the password!")
		if code != http.StatusUnauthorized || o.Left != left {
			t.Fatalf("a wrong password: %d %+v, want %d left", code, o, left)
		}
	}
	code, o := tryView(t, studio, garage, "not the password!")
	lock := int(viewpass.FirstLock.Seconds())
	if code != http.StatusTooManyRequests || o.RetryAfter < lock-5 || o.RetryAfter > lock {
		t.Fatalf("the last wrong password: %d %+v", code, o)
	}
	// Locked: the right password is not even checked.
	if code, _ := tryView(t, studio, garage, viewPassword); code != http.StatusTooManyRequests {
		t.Fatalf("the right password while locked: %d", code)
	}
	// Another machine of the workspace still views.
	if code, _ := tryView(t, attic, garage, viewPassword); code != http.StatusOK {
		t.Fatalf("another machine while studio is locked: %d", code)
	}
	var views struct {
		Locked []struct{ Viewer string } `json:"locked"`
	}
	if getJSON(t, garage.s.UnixHandler(nil), "/local/machines/views", &views); len(views.Locked) != 1 || views.Locked[0].Viewer != "studio" {
		t.Fatalf("locked: %+v", views)
	}
	log := auditLog(t, garage)
	for _, want := range []string{
		`"action":"view-open","status":401,"detail":"wrong password, 4 tries left, asked by web@studio"`,
		`"action":"view-open","status":401,"detail":"wrong password, 1 try left, asked by web@studio"`,
		`"device":"studio","action":"view-lock","status":429,"detail":"locked until `,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log has no line %s:\n%s", want, log)
		}
	}
	// A new password lifts no lock.
	if err := garage.s.Node.Views.ChangePassword("local", viewPassword, "another long password"); err != nil {
		t.Fatal(err)
	}
	if code, _ := tryView(t, studio, garage, "another long password"); code != http.StatusTooManyRequests {
		t.Fatalf("after a new password: %d", code)
	}
}

// A machine taken out of the workspace loses its view with its
// certificate, and the password alone opens nothing.
func TestViewEndsWhenTheMachineIsRemoved(t *testing.T) {
	garage, studio := viewPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	if code, _ := tryView(t, studio, garage, viewPassword); code != http.StatusOK {
		t.Fatalf("open: %d", code)
	}
	x, _ := studio.s.Node.Get("garage") // the certificate studio held
	if _, err := garage.s.Node.Remove(context.Background(), "studio"); err != nil {
		t.Fatal(err)
	}
	if views, _ := garage.s.Node.Viewers(); len(views) != 0 {
		t.Fatalf("a removed machine still views: %+v", views)
	}
	if !strings.Contains(auditLog(t, garage), `"action":"view-close","status":200,"detail":"machine removed, opened by web@studio"`) {
		t.Errorf("no view-close line for the removal:\n%s", auditLog(t, garage))
	}
	client, err := studio.s.Node.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"nonce": bytes.Repeat([]byte{9}, viewpass.NonceBytes)})
	resp, err := client.Post("https://"+garage.addr+"/node/v1/view/start", "application/json", bytes.NewReader(b))
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatalf("a removed machine starts a check: %d", resp.StatusCode)
		}
	}
}

// A paired phone or board, whatever its scope, never reaches the view
// calls: they are for machines of the workspace.
func TestViewCallsAreForMachinesOnly(t *testing.T) {
	garage := newDeck(t, "garage")
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/node/v1/view/start", "/node/v1/view/open", "/node/v1/view/close", "/node/v1/view/read"} {
		resp, err := garage.ts.Client().Post("https://"+garage.addr+path, "application/json", strings.NewReader(`{}`))
		if err != nil {
			continue // refused at the handshake
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s without a machine's certificate: %d", path, resp.StatusCode)
		}
	}
}
