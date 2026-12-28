package server

// Viewing another machine: the viewing machine's side.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// viewerPair is garage (viewed, with a management API stand-in) and studio
// (viewing), joined, with their links up.
func viewerPair(t *testing.T) (garage, studio *deck) {
	t.Helper()
	fast(t)
	garage, studio = viewPair(t)
	garage.s.AdminRead = (&viewAdmin{}).read
	garage.s.WireNode()
	garage.s.Node.Views.Home = "/Users/ada"
	run(t, garage)
	run(t, studio)
	waitFor(t, "studio reaches garage", awaySlack, func() bool { return reachable(studio, "garage") })
	return garage, studio
}

func viewErr(t *testing.T, err error) *node.ViewError {
	t.Helper()
	var ve *node.ViewError
	if !errors.As(err, &ve) {
		t.Fatalf("not a view error: %v", err)
	}
	return ve
}

func TestViewerOpensReadsAndLeaves(t *testing.T) {
	garage, studio := viewerPair(t)
	ctx := context.Background()
	n := studio.s.Node

	// Off until garage has a password; the hello says so.
	if ve := viewErr(t, func() error { _, err := n.OpenView(ctx, "garage", viewPassword, "web"); return err }()); ve.Reason != node.ViewOff {
		t.Fatalf("a view of a machine with no password: %+v", ve)
	}
	if got := n.CanView("garage"); got != node.CanViewOff {
		t.Fatalf("CanView before a password: %q", got)
	}
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "studio hears garage can be viewed", awaySlack, func() bool { return n.CanView("garage") == node.CanViewOn })

	// No view, no read.
	if ve := viewErr(t, func() error { _, err := n.ReadView(ctx, "garage", "settings"); return err }()); ve.Reason != node.ViewEnded {
		t.Fatalf("a read without a view: %+v", ve)
	}
	// A wrong password says how many tries are left.
	if ve := viewErr(t, func() error { _, err := n.OpenView(ctx, "garage", "not the password!", "web"); return err }()); ve.Reason != node.ViewWrong || ve.Left != viewpass.MaxTries-1 {
		t.Fatalf("a wrong password: %+v", ve)
	}
	if _, ok := n.Viewing("garage"); ok {
		t.Fatal("a view is open after a wrong password")
	}

	o, err := n.OpenView(ctx, "garage", viewPassword, "web")
	if err != nil {
		t.Fatal(err)
	}
	if o.Machine != "garage" || o.Idle != int(viewpass.IdleTime.Seconds()) || time.Until(o.Expires) > viewpass.MaxLife || time.Until(o.Expires) < viewpass.MaxLife-time.Minute {
		t.Fatalf("opened: %+v", o)
	}
	if v, ok := n.Viewing("garage"); !ok || v.Machine != "garage" {
		t.Fatalf("Viewing: %+v %v", v, ok)
	}
	// The machines list says garage can be viewed, and that it is.
	var list struct {
		Machines []struct {
			Name, View string
			Viewing    *node.ViewOpen
		}
	}
	if getJSON(t, studio.s.UnixHandler(nil), "/local/machines", &list); len(list.Machines) != 1 || list.Machines[0].View != "on" ||
		list.Machines[0].Viewing == nil || list.Machines[0].Viewing.Machine != "garage" {
		t.Fatalf("the machines list: %+v", list)
	}
	got, err := n.ReadView(ctx, "garage", "settings")
	if err != nil || string(got) != `{"cli":{"installed":true},"sound":true,"wifi":{"ssid":"home"}}` {
		t.Fatalf("settings: %s %v", got, err)
	}
	got, err = n.ReadView(ctx, "garage", "machines")
	if err != nil || !strings.Contains(string(got), `"name":"studio"`) {
		t.Fatalf("machines as garage sees them: %s %v", got, err)
	}
	// Not a read: refused here, before anything is sent.
	if ve := viewErr(t, func() error { _, err := n.ReadView(ctx, "garage", "diagnostics"); return err }()); ve.Reason != node.ViewNoRead {
		t.Fatalf("diagnostics: %+v", ve)
	}

	// Nothing of the view is on studio's disk: not the password, not the token.
	_ = filepath.WalkDir(studio.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(path)
		if strings.Contains(string(b), viewPassword) {
			t.Errorf("%s holds the view password", filepath.Base(path))
		}
		return nil
	})
	// Both sides wrote who and when.
	if log := auditLog(t, studio); !strings.Contains(log, `"device":"web","action":"view-open garage","status":200`) ||
		!strings.Contains(log, `"action":"view-open garage","status":401`) || strings.Contains(log, viewPassword) {
		t.Errorf("studio's audit log:\n%s", log)
	}
	if log := auditLog(t, garage); !strings.Contains(log, `"device":"studio","action":"view-open","status":200`) {
		t.Errorf("garage's audit log:\n%s", log)
	}

	// The owner ends it: the next read says so and the view is gone here.
	garage.s.Node.Views.End("local", "studio")
	if ve := viewErr(t, func() error { _, err := n.ReadView(ctx, "garage", "state"); return err }()); ve.Reason != node.ViewEnded || ve.Why != viewpass.EndedByOwner {
		t.Fatalf("a read after the owner ended the view: %+v", ve)
	}
	if _, ok := n.Viewing("garage"); ok {
		t.Fatal("the ended view is still held")
	}

	// Leaving ends it on garage at once.
	if _, err := n.OpenView(ctx, "garage", viewPassword, "web"); err != nil {
		t.Fatal(err)
	}
	if len(garage.s.Node.Views.Sessions()) != 1 {
		t.Fatalf("garage's views: %+v", garage.s.Node.Views.Sessions())
	}
	if !n.CloseView(ctx, "garage", "web") || n.CloseView(ctx, "garage", "web") {
		t.Fatal("leaving: want true, then false")
	}
	if len(garage.s.Node.Views.Sessions()) != 0 {
		t.Fatalf("garage still has a view after studio left: %+v", garage.s.Node.Views.Sessions())
	}
}

// The machine viewed must show it holds the verifier: one that lets any
// proof through is not read from.
func TestViewerChecksTheOtherMachine(t *testing.T) {
	garage, studio := viewerPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// A stand-in for garage that answers every open with a view and a
	// made-up signature, at the address studio dials.
	x, _ := studio.s.Node.Get("garage")
	fake := newFakeTarget(t, garage, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/node/v1/view/open" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"session": "made-up", "signature": []byte("not the signature it should be!!"),
			"idle": 900, "expires": time.Now().Add(time.Hour)})
		return true
	})
	_ = studio.s.Node.SetAddress("garage", fake)
	t.Cleanup(func() { _ = studio.s.Node.SetAddress("garage", x.Address) })
	ve := viewErr(t, func() error { _, err := studio.s.Node.OpenView(ctx, "garage", viewPassword, "web"); return err }())
	if ve.Reason != node.ViewRefused || !strings.Contains(ve.Message, "didn't show it knows the view password") {
		t.Fatalf("a machine without the verifier: %+v", ve)
	}
	if _, ok := studio.s.Node.Viewing("garage"); ok {
		t.Fatal("a view of it is held")
	}
}

// A machine out of reach, or one that isn't in the workspace, is not asked.
func TestViewerAwayAndUnknown(t *testing.T) {
	_, studio := viewPair(t)
	ctx := context.Background()
	// The links aren't up: garage is out of reach, and nothing is sent.
	if ve := viewErr(t, func() error { _, err := studio.s.Node.OpenView(ctx, "garage", viewPassword, "web"); return err }()); ve.Reason != node.ViewAway {
		t.Fatalf("a machine out of reach: %+v", ve)
	}
	if ve := viewErr(t, func() error { _, err := studio.s.Node.OpenView(ctx, "nowhere", viewPassword, "web"); return err }()); ve.Reason != node.ViewRefused {
		t.Fatalf("a machine that isn't one: %+v", ve)
	}
}

// newFakeTarget is a second listener with d's certificate and device
// checks, where answer may take a request before d's own handler does. It
// returns the listener's address.
func newFakeTarget(t *testing.T, d *deck, answer func(http.ResponseWriter, *http.Request) bool) string {
	t.Helper()
	cert, err := d.s.CA.ServerCert(filepath.Join(d.dir, "server-cert.pem"), filepath.Join(d.dir, "server-key.pem"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	real := d.s.DeviceHandler()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !answer(w, r) {
			real.ServeHTTP(w, r)
		}
	}))
	ts.EnableHTTP2 = true
	ts.TLS = d.s.TLSConfig(cert)
	ts.TLS.NextProtos = []string{"h2", "http/1.1"}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts.Listener.Addr().String()
}
