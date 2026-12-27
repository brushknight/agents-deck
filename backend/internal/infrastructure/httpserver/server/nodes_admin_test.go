package server

// The dashboard's Machines page: /admin/v1/machines (the same handlers as
// /local/machines), its colours, and checking a code before joining.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	machinerule "github.com/brushknight/agents-deck/backend/internal/domain/machine"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/pki"
)

type adminMachines struct {
	Enabled  bool   `json:"enabled"`
	Why      string `json:"why"`
	Name     string `json:"name"`
	Color    int    `json:"color"`
	Machines []struct {
		Name  string `json:"name"`
		Color int    `json:"color"`
	} `json:"machines"`
	Words map[string]string `json:"words"`
}

func TestAdminMachines(t *testing.T) {
	a, b := newDeck(t, "studio"), newDeck(t, "attic")
	for _, d := range []*deck{a, b} {
		d.s.Admin = &adminProbe{}
	}
	ha, hb := a.s.UnixHandler(nil), b.s.UnixHandler(nil)

	var alone adminMachines
	if code := getJSON(t, hb, "/admin/v1/machines", &alone); code != http.StatusOK || !alone.Enabled || alone.Name != "attic" ||
		alone.Color != 0 || len(alone.Machines) != 0 || alone.Words["away"] != node.AwayWord {
		t.Fatalf("alone: %d %+v", code, alone)
	}

	a.s.Node.Announce = func() []string { return []string{"192.0.2.7:7341", "studio.local:7341"} }
	w := post(t, ha, "/admin/v1/machines/invite", `{}`)
	var inv struct {
		Code, Fingerprint string
		Addresses         []string
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &inv) != nil || inv.Code == "" {
		t.Fatalf("invite: %d %s", w.Code, w.Body)
	}
	// Where the new machine can reach this one, for the line to run there.
	if strings.Join(inv.Addresses, " ") != "192.0.2.7:7341 studio.local:7341" {
		t.Fatalf("invite addresses: %v", inv.Addresses)
	}
	a.s.Node.Announce = nil

	// The check: right name and fingerprint; the code is still good after it.
	w = post(t, hb, "/admin/v1/machines/check", `{"address":"`+a.addr+`","code":"`+inv.Code+`"}`)
	var c node.Checked
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Name != "studio" || c.Fingerprint != pki.Fingerprint(a.s.CA.Cert.Raw) {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	// A code another machine made: its fingerprint doesn't match this address.
	other, _, err := newDeck(t, "garage").s.Node.Invite()
	if err != nil {
		t.Fatal(err)
	}
	if w := post(t, hb, "/admin/v1/machines/check", `{"address":"`+a.addr+`","code":"`+other+`"}`); w.Code != http.StatusBadGateway ||
		!strings.Contains(w.Body.String(), "isn't the machine that made this code") {
		t.Fatalf("check with another machine's code: %d %s", w.Code, w.Body)
	}
	if w := post(t, hb, "/admin/v1/machines/check", `{"address":"`+a.addr+`"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("check without a code: %d %s", w.Code, w.Body)
	}
	// A machine with a name kept for the deck can't join, so the check says so first.
	b.s.Node.Name = "web"
	if w := post(t, hb, "/admin/v1/machines/check", `{"address":"`+a.addr+`","code":"`+inv.Code+`"}`); w.Code != http.StatusBadGateway ||
		!strings.Contains(w.Body.String(), "kept for the deck") {
		t.Fatalf("check from a reserved name: %d %s", w.Code, w.Body)
	}
	b.s.Node.Name = "attic"
	// A new code cancels the one before it.
	w = post(t, ha, "/admin/v1/machines/invite", `{}`)
	var inv2 struct{ Code string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &inv2) != nil || inv2.Code == "" || inv2.Code == inv.Code {
		t.Fatalf("second invite: %d %s", w.Code, w.Body)
	}
	if w := post(t, hb, "/admin/v1/machines/join", `{"address":"`+a.addr+`","code":"`+inv.Code+`"}`); w.Code < 400 {
		t.Fatalf("join with the code a newer one replaced: %d %s", w.Code, w.Body)
	}
	if w := post(t, hb, "/admin/v1/machines/join", `{"address":"`+a.addr+`","code":"`+inv2.Code+`"}`); w.Code != http.StatusOK {
		t.Fatalf("join after the check: %d %s", w.Code, w.Body)
	}

	// Both name the same colours, from the service.
	want := machinerule.ColorsOf([]string{"studio", "attic"})
	for _, p := range []struct {
		h         http.Handler
		me, other string
	}{{ha, "studio", "attic"}, {hb, "attic", "studio"}} {
		var l adminMachines
		if code := getJSON(t, p.h, "/admin/v1/machines", &l); code != http.StatusOK || l.Name != p.me || l.Color != want[p.me] ||
			len(l.Machines) != 1 || l.Machines[0].Name != p.other || l.Machines[0].Color != want[p.other] {
			t.Fatalf("%s: %d %+v (want %v)", p.me, code, l, want)
		}
		var v1 adminMachines
		if code := getJSON(t, p.h, "/v1/machines", &v1); code != http.StatusOK || len(v1.Machines) != 1 || v1.Machines[0].Color != want[p.other] {
			t.Fatalf("%s /v1/machines: %d %+v", p.me, code, v1)
		}
	}
	if want["studio"] == want["attic"] {
		t.Fatalf("two machines, one colour: %v", want)
	}

	// The management API's own routes are still served next to them.
	if code := getJSON(t, ha, "/admin/v1/system", nil); code != http.StatusOK {
		t.Fatalf("GET /admin/v1/system beside the machines: %d", code)
	}

	// No workspace: the page is told why; agentctl still gets 501.
	a.s.Node = nil
	var off adminMachines
	if code := getJSON(t, a.s.UnixHandler(nil), "/admin/v1/machines", &off); code != http.StatusOK || off.Enabled || off.Why == "" {
		t.Fatalf("no workspace: %d %+v", code, off)
	}
	if code := getJSON(t, a.s.UnixHandler(nil), "/local/machines", nil); code != http.StatusNotImplemented {
		t.Fatalf("no workspace, /local: %d", code)
	}
}
