package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/model"
	"github.com/brushknight/agents-deck/backend/internal/node"
)

// The dashboard's machines API: on 127.0.0.1 behind the session, the same
// handlers as /local/machines, and never on the network listener (not even
// for a machine of the workspace).
func TestAdminMachines(t *testing.T) {
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	for _, d := range []*deck{a, b} {
		d.s.WebSession, d.s.LocalAddr = "websession", "127.0.0.1:7340"
		d.s.DeviceHosts = []string{"192.0.2.10", "192.0.2.11", "192.0.2.10"} // an address twice (two interfaces): listed once
	}
	hdr := map[string]string{"Cookie": sessionCookie + "=websession", "Origin": "http://127.0.0.1:7340"}

	// Invite on studio through the dashboard: the code, and the line to run.
	w := do(a.s.LocalHandler(), "POST", "/admin/v1/machines/invite", "", hdr)
	var inv struct {
		Code, Command, Port, Fingerprint string
		Addresses                        []string
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &inv) != nil || inv.Code == "" {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	if want := "agentctl machines join 192.0.2.10:" + a.s.Node.DevicePort + " " + inv.Code; inv.Command != want {
		t.Errorf("command: %q, want %q", inv.Command, want)
	}
	if len(inv.Addresses) != 2 {
		t.Errorf("addresses: %v", inv.Addresses)
	}
	// Check first, from attic's dashboard: studio made the code, and the
	// code isn't used (Join below still works). Attic itself didn't.
	body, _ := json.Marshal(map[string]string{"address": a.addr, "code": inv.Code})
	w = do(b.s.LocalHandler(), "POST", "/admin/v1/machines/check", string(body), hdr)
	var chk struct{ Name, Fingerprint string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &chk) != nil || chk.Name != "studio" || chk.Fingerprint != a.s.CA.Fingerprint() {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	wrong, _ := json.Marshal(map[string]string{"address": b.addr, "code": inv.Code})
	if w := do(b.s.LocalHandler(), "POST", "/admin/v1/machines/check", string(wrong), hdr); w.Code != http.StatusBadGateway {
		t.Errorf("check against a machine that didn't make the code: %d %s", w.Code, w.Body)
	}

	// Join from attic's dashboard: it says which CA it checked.
	w = do(b.s.LocalHandler(), "POST", "/admin/v1/machines/join", string(body), hdr)
	var joined struct{ Name, Fingerprint, Scope string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &joined) != nil {
		t.Fatalf("join: %d %s", w.Code, w.Body)
	}
	if joined.Name != "studio" || joined.Fingerprint != a.s.CA.Fingerprint() || joined.Scope == "" {
		t.Errorf("join: %+v", joined)
	}

	// Both list each other, on the dashboard and on /local (one implementation).
	a.s.Node.LocalAgents = func() []model.Agent { return []model.Agent{{ID: "k3f9a2"}, {ID: "p0q1r2"}} }
	for _, h := range []struct {
		name string
		h    http.Handler
		path string
	}{{"dashboard", a.s.LocalHandler(), "/admin/v1/machines"}, {"unix socket", a.s.UnixHandler(nil), "/local/machines"},
		{"unix socket admin", a.s.UnixHandler(nil), "/admin/v1/machines"}} {
		w := do(h.h, "GET", h.path, "", hdr)
		var r struct {
			Enabled  bool
			Name     string
			Platform string
			Agents   int
			Machines []MachineRow
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &r) != nil {
			t.Fatalf("%s: %d %s", h.name, w.Code, w.Body)
		}
		if h.path != "/local/machines" && !strings.Contains(w.Body.String(), `"words":{"askAfterSeconds":600,"askOffersStartHere":true,"away":"`+node.AwayWord+`","joinScope":"admin"}`) {
			t.Errorf("%s: words: %s", h.name, w.Body)
		}
		if !r.Enabled || r.Name != "studio" || r.Platform != node.Platform() || r.Agents != 2 || len(r.Machines) != 1 || r.Machines[0].Name != "attic" {
			t.Errorf("%s: %s", h.name, w.Body)
		}
	}

	// The network listener never serves it: not to a machine of the
	// workspace with its node certificate, not to anyone.
	x, _ := b.s.Node.Get("studio")
	client, err := b.s.Node.Client(x)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/admin/v1/machines", "/admin/v1/machines/invite", "/admin/v1/machines/check", "/admin/v1/machines/join",
		"/admin/v1/machines/remove", "/admin/v1/machines/leave", "/admin/v1/outbox", "/admin/v1/outbox/cancel"} {
		for _, m := range []string{"GET", "POST"} {
			req, _ := http.NewRequest(m, "https://"+a.addr+p, strings.NewReader(`{"name":"attic","key":"k"}`))
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode < 400 {
				t.Errorf("%s %s on the network listener: %d", m, p, resp.StatusCode)
			}
		}
	}
	if n := len(a.s.Node.List()); n != 1 {
		t.Errorf("studio's machines after the network calls: %d (a remove or leave got through)", n)
	}

	// Without a session, nothing.
	if c := do(a.s.LocalHandler(), "GET", "/admin/v1/machines", "", nil).Code; c != http.StatusUnauthorized {
		t.Errorf("without the session: %d", c)
	}
}

// Without a network listener (no Node), the dashboard is told why instead
// of an error; agentctl keeps its 501.
func TestAdminMachinesDisabled(t *testing.T) {
	s, _ := newTestServer()
	w := do(s.LocalHandler(), "GET", "/admin/v1/machines", "", map[string]string{"Cookie": sessionCookie + "=websession"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) || !strings.Contains(w.Body.String(), `"why":"`) {
		t.Errorf("dashboard: %d %s", w.Code, w.Body)
	}
	if c := do(s.UnixHandler(nil), "GET", "/local/machines", "", nil).Code; c != http.StatusNotImplemented {
		t.Errorf("unix socket: %d", c)
	}
}

// A machine that comes back gets one machine.back, after its outbox drained,
// with what went: 2 prompts and 1 answer. The first connection of a run is
// not a return. Its platform and agent count are in its state, and the
// waiting count changing redraws the screens.
func TestMachineBack(t *testing.T) {
	fast(t)
	a, b, ra, rb, ran := pair(t)
	b.s.Node.LocalAgents = func() []model.Agent { return []model.Agent{{ID: "k3f9a2", Slot: 0}, {ID: "p0q1r2", Slot: 1}} }
	b.s.Node.ReindexLocal()
	events, cancel := a.s.Node.Subscribe()
	defer cancel()
	run(t, a)
	run(t, b)
	waitFor(t, "online with its agents", 3*time.Second, func() bool {
		st := a.s.Node.States()
		return len(st) == 1 && st[0].Reachable && !st[0].Connecting && st[0].Agents == 2
	})
	if st := a.s.Node.States()[0]; st.Platform != node.Platform() {
		t.Errorf("platform: %+v", st)
	}

	ra.down()
	rb.down()
	waitFor(t, "out of reach", node.AwayAfter+time.Second, func() bool { return !reachable(a, "attic") })
	drain := func() []node.Event {
		var got []node.Event
		for {
			select {
			case e := <-events:
				got = append(got, e)
			default:
				return got
			}
		}
	}
	for _, e := range drain() {
		if e.Kind == "machine.back" {
			t.Fatalf("machine.back before any return: %+v", e)
		}
	}

	for _, p := range []string{"/v1/agents/k3f9a2/prompt", "/v1/agents/p0q1r2/prompt?x=1", "/v1/agents/k3f9a2/answer"} {
		if _, err := a.s.Node.Enqueue("attic", "local", "POST", p, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "a machines event for the waiting calls", 2*time.Second, func() bool {
		for _, e := range drain() {
			if e.Kind == "machines" {
				return true
			}
		}
		return false
	})

	ra.up(t, ra.addr)
	rb.up(t, rb.addr)
	var backs []node.Event
	end := time.After(node.BackoffMax + 2*time.Second)
loop:
	for {
		select {
		case e := <-events:
			if e.Kind == "machine.back" {
				backs = append(backs, e)
			}
		case <-end:
			break loop
		}
	}
	if len(ranList(ran[b])) != 3 {
		t.Fatalf("attic ran %d calls", len(ranList(ran[b])))
	}
	if len(backs) != 1 {
		t.Fatalf("machine.back events: %+v", backs)
	}
	e := backs[0]
	if e.Machine != "attic" || e.Since == "" || e.Back == "" || e.Delivered == nil ||
		*e.Delivered != (node.Delivered{Prompts: 2, Answers: 1}) {
		t.Errorf("machine.back: %+v %+v", e, e.Delivered)
	}
}
