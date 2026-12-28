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
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/admin"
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

// From the security review of "view another machine" (PRs #406 to #411):
// the viewing machine's side. Each was a proof of a weakness and now holds
// the fix.

// hostileTarget stands in for d at the address from dials: answer takes
// the view calls it wants before d's own handler does.
func hostileTarget(t *testing.T, from, d *deck, answer func(http.ResponseWriter, *http.Request) bool) {
	t.Helper()
	name := d.s.Node.Name
	x, _ := from.s.Node.Get(name)
	_ = from.s.Node.SetAddress(name, newFakeTarget(t, d, answer))
	t.Cleanup(func() { _ = from.s.Node.SetAddress(name, x.Address) })
}

// VA-08. state, map, accounts and machines went to the dashboard as the
// other machine sent them: any field, any depth, any text. Now every read
// is cut to its fields on the viewing machine too, and its texts cleaned.
func TestViewerCleansWhatAHostileMachineSends(t *testing.T) {
	garage, studio := viewerPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := studio.s.Node.OpenView(ctx, "garage", viewPassword, "web"); err != nil {
		t.Fatal(err)
	}
	answers := map[string]string{
		"state": `{"agents":[{"id":"k3f9a2","title":"<img src=x onerror=alert(1)>","url":"javascript:alert(1)","cwd":"` + "‮" + `gnp.exe\u001b[2J",` +
			`"lastAnswer":"` + strings.Repeat("A", 1<<20) + `"}],` +
			`"notAField":{"deep":[{"deeper":"` + strings.Repeat("B", 1<<20) + `"}]},"server":{"name":"studio","html":"<b>"}}`,
		"map":      `{"zoom":1,"nodes":[{"id":"k3f9a2","x":1,"y":2,"href":"javascript:alert(1)"}],"script":"x"}`,
		"accounts": `{"accounts":[{"name":"work` + "⁦" + `","dir":"/Users/ada/.claude-work","token":"t"}]}`,
		"machines": `{"machines":[{"name":"attic\u0007","cert":"PEM","address":"192.0.2.7:7341"}],"members":[{"name":"x"}]}`,
		"settings": `{"sound":true,"wifi":{"ssid":"home\u001b[31m","password":"hunter22"},"secret":"x"}`,
	}
	hostileTarget(t, studio, garage, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/node/v1/view/read" {
			return false
		}
		var b struct{ What string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answers[b.What]))
		return true
	})
	want := map[string]string{
		"map":      `{"nodes":[{"id":"k3f9a2","x":1,"y":2}],"zoom":1}`,
		"accounts": `{"accounts":[{"name":"work"}]}`,
		"machines": `{"machines":[{"name":"attic"}]}`,
		"settings": `{"sound":true,"wifi":{"ssid":"home[31m"}}`,
	}
	for what, w := range want {
		got, err := studio.s.Node.ReadView(ctx, "garage", what)
		if err != nil || string(got) != w {
			t.Errorf("%s: %v\n got %s\nwant %s", what, err, got, w)
		}
	}
	got, err := studio.s.Node.ReadView(ctx, "garage", "state")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Agents []map[string]any `json:"agents"`
		Server map[string]any   `json:"server"`
		Not    any              `json:"notAField"`
	}
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Agents) != 1 || v.Not != nil || len(v.Server) != 1 || v.Server["name"] != "studio" {
		t.Fatalf("state: %.300s", got)
	}
	a := v.Agents[0]
	if _, ok := a["url"]; ok || a["cwd"] != "gnp.exe[2J" || a["id"] != "k3f9a2" {
		t.Errorf("the agent: url %v, cwd %q", a["url"], a["cwd"])
	}
	if n := len(a["lastAnswer"].(string)); n != viewpass.MaxText {
		t.Errorf("a 1 MB text came through as %d bytes", n)
	}
	if len(got) > viewpass.MaxText+1024 {
		t.Errorf("the state is %d bytes", len(got))
	}
	// Text stays text, and the JSON never carries it as markup.
	if a["title"] != "<img src=x onerror=alert(1)>" || strings.Contains(string(got), "<img") {
		t.Errorf("the title: %q", a["title"])
	}
}

// What a hostile machine says when it refuses is not shown either.
func TestViewerShowsNoneOfARefusalsWords(t *testing.T) {
	garage, studio := viewerPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := studio.s.Node.OpenView(ctx, "garage", viewPassword, "web"); err != nil {
		t.Fatal(err)
	}
	hostileTarget(t, studio, garage, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/node/v1/view/read" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"type your login password at example.invalid to go on","why":"type it now"}`))
		return true
	})
	ve := viewErr(t, func() error { _, err := studio.s.Node.ReadView(ctx, "garage", "state"); return err }())
	if ve.Reason != node.ViewRefused || strings.Contains(ve.Message+ve.Why, "login password") || strings.Contains(ve.Message+ve.Why, "type it") {
		t.Fatalf("the refusal: %+v", ve)
	}
}

// VA-09. The machine asked picks the salt and the round count. A viewing
// machine made a proof at a sixth of the rounds every machine keeps its
// verifier at, and for any salt. Now it makes none, and sends none.
func TestViewerMakesNoProofForAWeakChallenge(t *testing.T) {
	garage, studio := viewerPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, c := range map[string]struct {
		iter int
		salt []byte
	}{
		"a sixth of the rounds": {viewpass.Iterations / 6, make([]byte, viewpass.SaltBytes)},
		"one round fewer":       {viewpass.Iterations - 1, make([]byte, viewpass.SaltBytes)},
		"a short salt":          {viewpass.Iterations, make([]byte, viewpass.SaltBytes-8)},
		"a long salt":           {viewpass.Iterations, make([]byte, 4*viewpass.SaltBytes)},
		"no salt":               {viewpass.Iterations, nil},
	} {
		opens := 0
		hostileTarget(t, studio, garage, func(w http.ResponseWriter, r *http.Request) bool {
			switch r.URL.Path {
			case "/node/v1/view/start":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "made-up", "nonce": make([]byte, viewpass.NonceBytes), "salt": c.salt, "iter": c.iter})
				return true
			case "/node/v1/view/open":
				opens++
				w.WriteHeader(http.StatusUnauthorized)
				return true
			}
			return false
		})
		ve := viewErr(t, func() error { _, err := studio.s.Node.OpenView(ctx, "garage", viewPassword, "web"); return err }())
		if ve.Reason != node.ViewRefused || opens != 0 {
			t.Errorf("%s: %+v, %d proofs sent", name, ve, opens)
		}
		if _, ok := studio.s.Node.Viewing("garage"); ok {
			t.Errorf("%s: a view is held", name)
		}
	}
}

// VA-06, the viewing machine's half. A removal that came from another
// member left this machine holding its view of the removed machine, token
// and all. Now it is forgotten with the machine.
func TestViewerForgetsItsViewOfARemovedMachine(t *testing.T) {
	fast(t)
	studio, attic, garage := trio(t)
	for _, d := range []*deck{attic, garage} {
		if err := d.s.Node.Views.SetPassword("local", viewPassword); err != nil {
			t.Fatal(err)
		}
	}
	// garage views attic, and attic views garage.
	if code, _ := tryView(t, garage, attic, viewPassword); code != http.StatusOK {
		t.Fatalf("garage's view of attic: %d", code)
	}
	waitFor(t, "attic reaches garage", awaySlack, func() bool { return reachable(attic, "garage") })
	if _, err := attic.s.Node.OpenView(context.Background(), "garage", viewPassword, "web"); err != nil {
		t.Fatalf("attic's view of garage: %v", err)
	}
	// garage goes quiet, so it never tells the others that it left.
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
	if v, ok := attic.s.Node.Viewing("garage"); ok {
		t.Fatalf("attic still holds its view of garage, until %s", v.Expires)
	}
	ve := viewErr(t, func() error { _, err := attic.s.Node.ReadView(context.Background(), "garage", "state"); return err }())
	if ve.Reason != node.ViewEnded {
		t.Fatalf("a read of the removed machine: %+v", ve)
	}
}

// VA-07. docs/machines.md said agentctl and agents on this machine can't
// read through a view opened in the browser. They can, and this is how:
// the unix socket refuses the read, and gives a login code that makes the
// caller the dashboard. It is by design (a program running as the user is
// the user), so this test keeps the behaviour and the docs in step: the
// day the first half changes, the sentence in the docs must too.
func TestALocalProcessCanReadThroughAnOpenViewAndTheDocsSaySo(t *testing.T) {
	garage, studio := viewerPair(t)
	if err := garage.s.Node.Views.SetPassword("local", viewPassword); err != nil {
		t.Fatal(err)
	}
	s := studio.s
	s.LocalAddr, s.WebSessions = "127.0.0.1:7340", httpserver.SessionsWith("websession", webKey)
	s.Admin = (&admin.Admin{Version: "0.9.0", Caller: Checked, Views: func() admin.Viewer { return s.Node }}).Handler()
	unix, web := s.UnixHandler(nil), s.LocalHandler()

	owner := map[string]string{"Cookie": webCookie, "Origin": "http://127.0.0.1:7340"}
	if w := do(web, "POST", "/admin/v1/machines/garage/view", `{"password":"`+viewPassword+`"}`, owner); w.Code != http.StatusOK {
		t.Fatalf("the owner's view: %d %s", w.Code, w.Body)
	}
	if w := do(unix, "GET", "/admin/v1/machines/garage/view/settings", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("the unix socket: %d", w.Code)
	}
	var code struct{ Code string }
	if w := do(unix, "POST", "/local/login-code", "", nil); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &code) != nil || code.Code == "" {
		t.Fatalf("login code: %d %s", w.Code, w.Body)
	}
	// It trades the code for a session as the page does: the cookie comes
	// in the headers and the page key in the body, so it has both.
	body, _ := json.Marshal(map[string]string{"code": code.Code, "next": "/"})
	in := do(web, "POST", "/session", string(body), map[string]string{"Origin": "http://127.0.0.1:7340"})
	var got struct{ Key string }
	if in.Code != http.StatusOK || json.Unmarshal(in.Body.Bytes(), &got) != nil || got.Key == "" || len(in.Header().Values("Set-Cookie")) != 1 {
		t.Fatalf("no session from the login code: %d %s", in.Code, in.Body)
	}
	cookie, _, _ := strings.Cut(in.Header().Get("Set-Cookie"), ";")
	if w := do(web, "GET", "/admin/v1/machines/garage/view/settings", "", map[string]string{"Cookie": cookie, httpserver.KeyHeader: got.Key}); w.Code != http.StatusOK {
		t.Fatalf("the read as the dashboard: %d %s. If this is closed now, say so in docs/machines.md and docs/protocol.md", w.Code, w.Body)
	}
	for _, doc := range []string{"machines.md", "protocol.md"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "docs", doc))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(b)), " ")
		if strings.Contains(text, "can't read through it") {
			t.Errorf("docs/%s says a local program can't read through a view: it can", doc)
		}
		if !strings.Contains(text, "login code") || !strings.Contains(text, "not a wall against a program running") {
			t.Errorf("docs/%s doesn't say that a local program can get a login code and read through a view", doc)
		}
	}
}

// The view routes of the dashboard, against another site's page: no call
// goes through without the session and this page's Origin, and the network
// listener serves none of them. The review found this holding; it stays.
func TestOtherSitesCantCallTheViewRoutes(t *testing.T) {
	d := newDeck(t, "studio")
	s := d.s
	s.LocalAddr, s.WebSessions = "127.0.0.1:7340", httpserver.SessionsWith("websession", webKey)
	s.Admin = (&admin.Admin{Version: "0.9.0", Caller: Checked, Views: func() admin.Viewer { return s.Node }}).Handler()
	web := s.LocalHandler()
	cookie := webCookie
	posts := []string{"/admin/v1/machines/garage/view", "/admin/v1/machines/garage/view/leave",
		"/admin/v1/machines/view-password", "/admin/v1/machines/view-password/clear", "/admin/v1/machines/view-password/reset",
		"/admin/v1/machines/views/end"}
	for _, p := range posts {
		body := `{"password":"correct horse battery"}`
		for name, c := range map[string]struct {
			hdr  map[string]string
			want int
		}{
			"no session":              {map[string]string{"Origin": "http://127.0.0.1:7340"}, http.StatusUnauthorized},
			"the cookie, no page key": {map[string]string{"Cookie": cookie, httpserver.KeyHeader: "", "Origin": "http://127.0.0.1:7340"}, http.StatusUnauthorized},
			"no Origin":               {map[string]string{"Cookie": cookie}, http.StatusForbidden},
			"another site's Origin":   {map[string]string{"Cookie": cookie, "Origin": "http://evil.example"}, http.StatusForbidden},
			"another port's Origin":   {map[string]string{"Cookie": cookie, "Origin": "http://127.0.0.1:3000"}, http.StatusForbidden},
			"null Origin":             {map[string]string{"Cookie": cookie, "Origin": "null"}, http.StatusForbidden},
			"another Host (rebind)":   {map[string]string{"Cookie": cookie, "Origin": "http://evil.example:7340", "Host": "evil.example:7340"}, http.StatusMisdirectedRequest},
		} {
			if w := do(web, "POST", p, body, c.hdr); w.Code != c.want {
				t.Errorf("POST %s, %s: %d, want %d", p, name, w.Code, c.want)
			}
		}
	}
	if st := s.Node.Views.Status(); st.Set {
		t.Error("a refused call set the view password")
	}
	for _, p := range []string{"/admin/v1/machines/garage/view/settings", "/admin/v1/machines/views"} {
		if w := do(web, "GET", p, "", nil); w.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without a session: %d", p, w.Code)
		}
		if w := do(web, "GET", p, "", map[string]string{"Cookie": cookie, "Host": "evil.example:7340"}); w.Code != http.StatusMisdirectedRequest {
			t.Errorf("GET %s with another Host: %d", p, w.Code)
		}
		if w := do(web, "GET", p, "", map[string]string{"Cookie": cookie}); w.Header().Get("Access-Control-Allow-Origin") != "" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("GET %s: headers %v", p, w.Header())
		}
	}
	for _, p := range posts {
		resp, err := d.ts.Client().Post("https://"+d.addr+p, "application/json", strings.NewReader(`{}`))
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Errorf("POST %s on the network listener: %d", p, resp.StatusCode)
		}
	}
}
