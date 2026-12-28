package server

// Tests from the security review of "view another machine" (PRs #406 to
// #411), on two or three machines over the link. Each was a proof of a
// weakness and now holds the fix.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/diagnostics"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// viewsAnswer is GET /local/machines/views.
type viewsAnswer struct {
	Views  []struct{ Viewer string } `json:"views"`
	Locked []struct{ Viewer string } `json:"locked"`
	All    struct {
		LockedUntil time.Time `json:"lockedUntil"`
		Wrong       int       `json:"wrong"`
		Unreadable  string    `json:"unreadable"`
	} `json:"all"`
}

// doctorLines is what agentctl doctor says about the workspace on d.
func doctorLines(d *deck) string {
	var b strings.Builder
	for _, p := range diagnostics.WorkspaceProblemsOf(d.s.Node.WorkspaceFacts()) {
		b.WriteString(p.Detail + " | " + p.Fix + "\n")
	}
	return b.String()
}

// VA-01, over the link: wrong passwords from several machines add up, and
// TotalTries of them lock viewing for every machine. The owner sees it in
// agentctl machines views, in agentctl doctor and in the audit log.
func TestViewWrongPasswordsFromAllMachinesLockViewing(t *testing.T) {
	// The file is there before the service first reads it, as after a
	// restart: it reads the count once and keeps it in memory.
	garage := newDeck(t, "garage")
	// The count so far, as a restart would find it: 18 wrong passwords in
	// the last minutes, from machines that are gone again.
	recent := make([]time.Time, viewpass.TotalTries-2)
	for i := range recent {
		recent[i] = time.Now().Add(-time.Duration(i) * time.Second)
	}
	kept, _ := json.Marshal(viewpass.Tries{Machines: map[string]viewpass.Attempts{}, All: viewpass.Budget{Recent: recent, Last: recent[0]}})
	if err := os.WriteFile(filepath.Join(garage.dir, "view-attempts.json"), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	studio, attic := newDeck(t, "studio"), newDeck(t, "attic")
	join(t, garage, studio, garage.addr)
	join(t, garage, attic, garage.addr)
	if code, o := tryView(t, studio, garage, "not the password!"); code != http.StatusUnauthorized || o.Left != viewpass.MaxTries-1 {
		t.Fatalf("studio's wrong password: %d %+v", code, o)
	}
	code, o := tryView(t, attic, garage, "not the password!")
	lock := int(viewpass.FirstTotalLock.Seconds())
	if code != http.StatusTooManyRequests || !o.All || o.RetryAfter < lock-5 || o.RetryAfter > lock {
		t.Fatalf("the wrong password that fills the count: %d %+v", code, o)
	}
	// Nobody views now: not studio with the right password.
	if code, o := tryView(t, studio, garage, viewPassword); code != http.StatusTooManyRequests || !o.All {
		t.Fatalf("the right password while viewing is locked: %d %+v", code, o)
	}
	var views viewsAnswer
	if getJSON(t, garage.s.UnixHandler(nil), "/local/machines/views", &views); views.All.LockedUntil.IsZero() || len(views.Locked) != 0 {
		t.Fatalf("agentctl machines views: %+v", views)
	}
	if lines := doctorLines(garage); !strings.Contains(lines, "no machine can view this one until") || !strings.Contains(lines, "20 within an hour, or 50 within a day") {
		t.Fatalf("agentctl doctor: %q", lines)
	}
	if log := auditLog(t, garage); !strings.Contains(log, `"device":"attic","action":"view-lock-all","status":429,"detail":"20 wrong passwords within 1h0m0s from all machines together: viewing is locked for every machine until `) {
		t.Fatalf("audit log:\n%s", log)
	}
}

// VA-04, over the link. A view-attempts.json that can't be read used to be
// set aside, and every lock went with it. Now every machine is locked out
// while it can't be read, the file isn't touched, and the lock in it is
// back when it reads.
func TestViewAttemptsThatCantBeReadLockViewing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file without permission")
	}
	// The file is there before the service first reads it, as after a
	// restart: it reads the count once and keeps it in memory.
	garage := newDeck(t, "garage")
	path := filepath.Join(garage.dir, "view-attempts.json")
	until := time.Now().Add(viewpass.MaxLock).UTC().Truncate(time.Second)
	kept, _ := json.Marshal(viewpass.Tries{Machines: map[string]viewpass.Attempts{"studio": {Locks: 7, LockedUntil: until, Last: time.Now()}}})
	if err := os.WriteFile(path, kept, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	studio, attic := newDeck(t, "studio"), newDeck(t, "attic")
	join(t, garage, studio, garage.addr)
	join(t, garage, attic, garage.addr)
	for _, from := range []*deck{studio, attic} {
		if code, o := tryView(t, from, garage, viewPassword); code != http.StatusTooManyRequests || !o.All {
			t.Fatalf("%s while the count can't be read: %d %+v", from.s.Node.Name, code, o)
		}
	}
	if lines := doctorLines(garage); !strings.Contains(lines, "the count of wrong view passwords can't be read") {
		t.Fatalf("agentctl doctor: %q", lines)
	}
	if aside, _ := filepath.Glob(path + ".bad-*"); len(aside) != 0 {
		t.Fatalf("set aside: %v", aside)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != string(kept) {
		t.Fatalf("the file was touched: %v %s", err, now)
	}
	if code, _ := tryView(t, attic, garage, viewPassword); code != http.StatusOK {
		t.Fatalf("attic once the count reads: %d", code)
	}
	if code, o := tryView(t, studio, garage, viewPassword); code != http.StatusTooManyRequests || o.All {
		t.Fatalf("studio once the count reads: %d %+v", code, o)
	}
	if lines := doctorLines(garage); strings.Contains(lines, "can't be read") {
		t.Fatalf("agentctl doctor once it reads: %q", lines)
	}
}

// VA-06, the viewed machine's half. A machine removed by another member
// (the usual way: the removal comes in with the member list) that never
// says goodbye itself used to keep its view in the list, with no
// view-close line. Now the removal ends it, wherever it was made.
func TestViewEndsWhenAnotherMemberRemovesTheMachine(t *testing.T) {
	fast(t)
	studio, attic, garage := trio(t)
	if err := attic.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	if code, _ := tryView(t, garage, attic, viewPassword); code != http.StatusOK {
		t.Fatalf("garage's view of attic: %d", code)
	}
	// garage goes quiet, as a machine that was stolen or switched off
	// would: it answers nobody and reaches nobody, so it never tells the
	// others that it left.
	for _, name := range []string{"studio", "attic"} {
		_ = garage.s.Node.SetAddress(name, "127.0.0.1:1")
	}
	garage.ts.CloseClientConnections()
	garage.ts.Listener.Close()

	// studio removes garage. attic learns it from the member list.
	if _, err := studio.s.Node.Remove(context.Background(), "garage"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "attic forgetting garage", 10*time.Second, func() bool { return gone(attic, "garage") })
	waitFor(t, "garage's view of attic ending", 5*time.Second, func() bool { return len(attic.s.Node.Views.Sessions()) == 0 })
	waitFor(t, "the view-close line", 5*time.Second, func() bool {
		return strings.Contains(auditLog(t, attic), `"device":"garage","action":"view-close","status":200,"detail":"machine removed, opened by web@garage"`)
	})
}

// VA-10. The scope of the viewing machine was never looked at: one whose
// scope the owner lowered kept its view and opened new ones. Now viewing
// needs admin: a lower scope ends the open view and refuses a new one, and
// so does a machine that is held (revoked until an admin lets it back).
func TestViewNeedsAdminScope(t *testing.T) {
	fast(t)
	garage, studio := viewPair(t)
	garage.run(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	code, o := tryView(t, studio, garage, viewPassword)
	if code != http.StatusOK {
		t.Fatalf("open: %d", code)
	}
	for _, scope := range []access.Scope{access.View, access.Act} {
		if err := garage.s.Devices.SetScope("studio", scope); err != nil {
			t.Fatal(err)
		}
		// The open view ends by itself, without a call from studio.
		waitFor(t, "the view ending with scope "+string(scope), 5*time.Second, func() bool { return len(garage.s.Node.Views.Sessions()) == 0 })
		var refused struct {
			Error string `json:"error"`
		}
		if code := nodePost(t, studio, garage, "/node/v1/view/close", map[string]any{"session": o.Session}, &refused); code != http.StatusForbidden ||
			!strings.Contains(refused.Error, "needs admin, it has "+string(scope)) {
			t.Fatalf("a call with the old view, scope %s: %d %+v", scope, code, refused)
		}
		if code, got := tryView(t, studio, garage, viewPassword); code != http.StatusForbidden {
			t.Fatalf("a new view with scope %s: %d %+v", scope, code, got)
		}
		if err := garage.s.Devices.SetScope("studio", access.Admin); err != nil {
			t.Fatal(err)
		}
		if code, o = tryView(t, studio, garage, viewPassword); code != http.StatusOK {
			t.Fatalf("a view with admin again: %d", code)
		}
	}
	log := auditLog(t, garage)
	for _, want := range []string{
		`"device":"studio","action":"view-close","status":200,"detail":"scope lowered, opened by web@studio"`,
		`"device":"studio","action":"view-open","status":403,"detail":"refused: studio may not view garage: that needs admin, it has view"`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log has no line %s:\n%s", want, log)
		}
	}
	// A wrong password isn't counted for a machine that may not view: the
	// scope is looked at first.
	if a := garage.s.Node.Views.Guard(); a.Wrong != 0 {
		t.Errorf("counted: %+v", a)
	}
	// Held: revoked until an admin lets it back. Its view ends, and it
	// opens no other.
	if err := garage.s.Devices.Revoke("studio"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the view of a held machine ending", 5*time.Second, func() bool { return len(garage.s.Node.Views.Sessions()) == 0 })
	if code, _ := tryView(t, studio, garage, viewPassword); code == http.StatusOK {
		t.Fatal("a held machine opened a view")
	}
}

// VA-11, over the link. studio, locked out after five wrong passwords,
// used to get in with one POST on garage's unix socket (as an agent on
// garage would send, prompted from studio): the password was replaced
// with no question, and the lock lifted. Now the POST is refused without
// the current password, and the reset, which asks nothing, leaves studio
// locked out and says what happened.
func TestALocalProcessCantReplaceThePasswordQuietly(t *testing.T) {
	garage, studio := viewPair(t)
	garage.s.Admin = &adminProbe{}
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	if code, _ := tryView(t, studio, garage, viewPassword); code != http.StatusOK {
		t.Fatal("the owner's own view")
	}
	for i := 0; i < viewpass.MaxTries; i++ {
		tryView(t, studio, garage, "not the password!")
	}
	if code, _ := tryView(t, studio, garage, viewPassword); code != http.StatusTooManyRequests {
		t.Fatalf("not locked: %d", code)
	}
	const chosen = "chosen on another machine"
	unix := garage.s.UnixHandler(nil)
	if w := post(t, unix, "/local/machines/view-password", `{"password":"`+chosen+`"}`); w.Code != http.StatusForbidden {
		t.Fatalf("a new password without the current one: %d %s", w.Code, w.Body)
	}
	if code, _ := tryView(t, studio, garage, chosen); code != http.StatusTooManyRequests {
		t.Fatalf("studio after the refused change: %d", code)
	}
	// The reset goes through, and is loud.
	if w := post(t, unix, "/local/machines/view-password/reset", `{"password":"`+chosen+`"}`); w.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if code, o := tryView(t, studio, garage, chosen); code != http.StatusTooManyRequests || o.All {
		t.Fatalf("studio after the reset, still locked out: %d %+v", code, o)
	}
	if views, locked := garage.s.Node.Viewers(); len(views) != 0 || len(locked) != 1 || locked[0].Viewer != "studio" {
		t.Fatalf("after the reset: views %+v, locked %+v", views, locked)
	}
	log := auditLog(t, garage)
	for _, want := range []string{
		`"device":"local","action":"view-password set","status":403,"detail":"refused: not the current password"`,
		`"device":"local","action":"view-password reset","status":200,"detail":"without the current password; every view ended, no lock lifted"`,
		`"action":"view-close","status":200,"detail":"password changed, opened by web@studio"`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log has no line %s:\n%s", want, log)
		}
	}
	if lines := doctorLines(garage); !strings.Contains(lines, "view password was reset") {
		t.Fatalf("agentctl doctor: %q", lines)
	}
	var st viewStatus
	if getJSON(t, unix, "/local/machines", &st); st.ViewPassword == nil || !st.ViewPassword.Set {
		t.Fatalf("status: %+v", st.ViewPassword)
	}
}

// VA-10, for the reads. A machine whose scope the owner lowered to view
// used to keep reading settings, devices and MCP token names, which are
// admin pages on the machine itself. Now it reads nothing: not through the
// view it had, and it gets no other.
func TestALowerScopeReadsNothing(t *testing.T) {
	garage, studio := viewPair(t)
	garage.s.AdminRead = func(context.Context, string, access.Caller) (any, error) {
		return map[string]any{"sound": true}, nil
	}
	garage.s.WireNode()
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	code, o := tryView(t, studio, garage, viewPassword)
	if code != http.StatusOK {
		t.Fatalf("open: %d", code)
	}
	read := func(what string) (int, map[string]any) {
		var got map[string]any
		return nodePost(t, studio, garage, "/node/v1/view/read", map[string]any{"session": o.Session, "what": what}, &got), got
	}
	if code, got := read("settings"); code != http.StatusOK || got["sound"] != true {
		t.Fatalf("a read with admin scope: %d %v", code, got)
	}
	if err := garage.s.Devices.SetScope("studio", access.View); err != nil {
		t.Fatal(err)
	}
	for _, what := range []string{"settings", "devices", "mcp", "state"} {
		if code, got := read(what); code != http.StatusForbidden || got["sound"] != nil {
			t.Errorf("read %s with view scope: %d %v", what, code, got)
		}
	}
	if views, _ := garage.s.Node.Viewers(); len(views) != 0 {
		t.Fatalf("the view is still open: %+v", views)
	}
	if code, _ := tryView(t, studio, garage, viewPassword); code != http.StatusForbidden {
		t.Fatalf("a new view with view scope: %d", code)
	}
	// With admin again the old view stays ended: the password is asked again.
	if err := garage.s.Devices.SetScope("studio", access.Admin); err != nil {
		t.Fatal(err)
	}
	if code, _ := read("settings"); code != http.StatusUnauthorized {
		t.Fatalf("the old view after the scope came back: %d", code)
	}
}
