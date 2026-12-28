package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/filestore"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// The magic trick: off, nothing happens; on, the receiver takes what the
// giver shows, the giver loses those agents, everyone else (the receiver too)
// sees everything, and each of the two learns its part and its corners.
func TestMagicTrick(t *testing.T) {
	reg := &devices.Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	giver, err := reg.Board("aa:01", "wall-panel", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	receiver, _ := reg.Board("aa:02", "small-board", "1.0.0")
	other, _ := reg.Board("aa:03", "other-board", "1.0.0")
	s := &Server{Store: store.New(nil, "test deck", "0.0.0"), Devices: reg}
	st := model.State{Agents: []model.Agent{{ID: "a1", Slot: 0}, {ID: "a2", Slot: 1}, {ID: "a3", Slot: 20}}}
	ids := func(st model.State) string {
		var out []string
		for _, a := range st.Agents {
			out = append(out, a.ID)
		}
		return strings.Join(out, ",")
	}
	post := func(path, who, body string) int {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if who != "" { // a board, as the device listener checks it
			r = httpserver.WithChecked(r, deviceCaller(devices.Device{Name: who, Scope: access.Act}))
		}
		w := httptest.NewRecorder()
		s.apiRoutes().ServeHTTP(w, r) // the route's handler (infrastructure/httpserver/handlers/deck)
		return w.Code
	}

	// Off: a take is refused, nobody gets a part.
	if code := post("/v1/stash", receiver.Name, `{"all": true}`); code != http.StatusConflict {
		t.Fatalf("off: %d", code)
	}
	if v := s.DeckModel().View(st, giver.Name); v.Magic != nil || ids(v) != "a1,a2,a3" {
		t.Fatalf("off, the giver: %+v %s", v.Magic, ids(v))
	}

	// The receiver needs a motion sensor; corners must be corners.
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err == nil {
		t.Fatal("a receiver without a motion sensor was accepted")
	}
	reg.SetMotion(receiver.Name, true)
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name, GiverLeave: "middle"}); err == nil {
		t.Fatal("a corner that isn't one was accepted")
	}
	if err := reg.SetMagic(devices.Magic{On: true, Giver: receiver.Name, Receiver: receiver.Name}); err == nil {
		t.Fatal("the same device as giver and receiver was accepted")
	}
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}

	// On: parts and the default corners.
	if v := s.DeckModel().View(st, receiver.Name); v.Magic == nil || v.Magic.Role != "receiver" || v.Magic.Arrive != "top-right" || v.Magic.Leave != "bottom-right" {
		t.Fatalf("the receiver's part: %+v", v.Magic)
	}
	if v := s.DeckModel().View(st, giver.Name); v.Magic == nil || v.Magic.Role != "giver" || v.Magic.Taken || v.Magic.Leave != "bottom-left" || v.Magic.Arrive != "top-left" {
		t.Fatalf("the giver's part: %+v", v.Magic)
	}
	if v := s.DeckModel().View(st, other.Name); v.Magic != nil {
		t.Fatalf("another board got a part: %+v", v.Magic)
	}

	// Only the receiver takes; only the giver's view counts.
	if code := post("/v1/stash", other.Name, `{"ids": ["a1"]}`); code != http.StatusForbidden {
		t.Fatalf("another board took: %d", code)
	}
	post("/v1/magic/view", giver.Name, `{"ids": ["a2", "a3"]}`)
	post("/v1/magic/view", other.Name, `{"ids": ["a1"]}`)
	s.held.mu.Lock()
	view := strings.Join(s.held.view, ",")
	s.held.mu.Unlock()
	if view != "a2,a3" {
		t.Fatalf("the giver's view: %s", view)
	}
	if code := post("/v1/stash", receiver.Name, `{"ids": ["a2", "a3"]}`); code != http.StatusNoContent {
		t.Fatalf("take: %d", code)
	}
	for viewer, want := range map[string]string{giver.Name: "a1", receiver.Name: "a1,a2,a3", other.Name: "a1,a2,a3", "local": "a1,a2,a3"} {
		if got := ids(s.DeckModel().View(st, viewer)); got != want {
			t.Errorf("%s sees %q, want %q", viewer, got, want)
		}
	}
	if v := s.DeckModel().View(st, giver.Name); !v.Magic.Taken {
		t.Error("the giver isn't told they are taken")
	}

	// Given back.
	if code := post("/v1/stash", receiver.Name, `{"ids": []}`); code != http.StatusNoContent {
		t.Fatalf("give back: %d", code)
	}
	if v := s.DeckModel().View(st, giver.Name); ids(v) != "a1,a2,a3" || v.Magic.Taken {
		t.Errorf("given back: %s %+v", ids(v), v.Magic)
	}

	// Switched off: what was held is dropped, nobody has a part.
	post("/v1/stash", receiver.Name, `{"ids": ["a1"]}`)
	if err := reg.SetMagic(devices.Magic{}); err != nil {
		t.Fatal(err)
	}
	s.MagicChanged()
	if v := s.DeckModel().View(st, giver.Name); v.Magic != nil || ids(v) != "a1,a2,a3" {
		t.Errorf("switched off: %+v %s", v.Magic, ids(v))
	}

	// Bad bodies.
	if code := post("/v1/stash", receiver.Name, `{}`); code != http.StatusBadRequest {
		t.Errorf("no ids: %d", code)
	}
	many := `{"ids": ["` + strings.Repeat(`x", "`, 16) + `x"]}`
	if code := post("/v1/stash", receiver.Name, many); code != http.StatusBadRequest {
		t.Errorf("17 ids: %d", code)
	}
}

// The event stream sends each caller its own state: with the magic trick on,
// the giver's first frame has the giver's part, the receiver's the
// receiver's, and another board's none.
func TestEventStreamIsTheCallersOwn(t *testing.T) {
	reg := &devices.Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	giver, _ := reg.Board("aa:01", "wall-panel", "1.0.0")
	receiver, _ := reg.Board("aa:02", "small-board", "1.0.0")
	other, _ := reg.Board("aa:03", "other-board", "1.0.0")
	reg.SetMotion(receiver.Name, true)
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: store.New(nil, "test deck", "0.0.0"), Devices: reg}
	first := func(d devices.Device) string {
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.apiRoutes().ServeHTTP(w, httpserver.WithChecked(r, deviceCaller(devices.Device{Name: d.Name, Scope: access.View})))
		})
		frames, stop := stream(t, h)
		defer stop()
		return waitFrame(t, frames, "state", "")
	}
	for _, c := range []struct {
		d          devices.Device
		has, hasnt string
	}{
		{giver, `"role":"giver"`, `"role":"receiver"`},
		{receiver, `"role":"receiver"`, `"role":"giver"`},
		{other, "", `"magic"`},
	} {
		got := first(c.d)
		if !strings.Contains(got, c.has) || strings.Contains(got, c.hasnt) {
			t.Errorf("%s's first state: %s", c.d.Name, got)
		}
	}
}

// Giving the agents back: the receiver may, and so may this computer, known
// by where the request came in (the unix socket), never by its name. Another
// device's give-back changes nothing, even one called "local": a device
// saved under that name before it was kept, coming in like any device.
func TestGiveBackOnlyReceiverOrThisComputer(t *testing.T) {
	reg := &devices.Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	giver, _ := reg.Board("aa:01", "wall-panel", "1.0.0")
	receiver, _ := reg.Board("aa:02", "small-board", "1.0.0")
	other, _ := reg.Board("aa:03", "other-board", "1.0.0")
	reg.SetMotion(receiver.Name, true)
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}
	if err := reg.AddNetwork("local", access.Act, "01", "ab"); !errors.Is(err, devices.ErrReservedName) {
		t.Fatalf("a device named local: %v", err)
	}
	s := &Server{Store: store.New(nil, "test deck", "0.0.0"), Devices: reg}
	st := model.State{Agents: []model.Agent{{ID: "a1", Slot: 0}, {ID: "a2", Slot: 1}}}
	taken := func() bool { v := s.DeckModel().View(st, giver.Name); return v.Magic != nil && v.Magic.Taken }
	take := func() {
		t.Helper()
		if code, _ := asDevice(s, devices.Device{Name: receiver.Name, Scope: access.Act}, http.MethodPost, "/v1/stash", []byte(`{"ids": ["a1"]}`)); code != http.StatusNoContent || !taken() {
			t.Fatalf("take: %d", code)
		}
	}
	// Devices, through the same path as a board or the device listener.
	for _, name := range []string{other.Name, "local", "web", "telegram"} {
		take()
		code, _ := asDevice(s, devices.Device{Name: name, Scope: access.Act}, http.MethodPost, "/v1/stash", []byte(`{"ids": []}`))
		if code != http.StatusNoContent || !taken() {
			t.Errorf("give back from the device %q: %d, taken %v", name, code, taken())
		}
	}
	// The dashboard on loopback, signed in: it was never this computer for
	// the give-back (its caller was web), and it isn't now.
	s.Static, s.LocalAddr, s.WebSessions = fstest.MapFS{}, "127.0.0.1:7777", httpserver.SessionsWith("websession", webKey)
	take()
	dash := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7777/v1/stash", strings.NewReader(`{"ids": []}`))
	dash.Header.Set("Origin", "http://127.0.0.1:7777")
	dash.Header.Set("Cookie", httpserver.SessionCookie("127.0.0.1:7777")+"=websession")
	dash.Header.Set(httpserver.KeyHeader, webKey)
	w := httptest.NewRecorder()
	s.LocalHandler().ServeHTTP(w, dash)
	if w.Code != http.StatusNoContent || !taken() {
		t.Errorf("give back from the dashboard: %d, taken %v", w.Code, taken())
	}
	asDevice(s, devices.Device{Name: receiver.Name, Scope: access.Act}, http.MethodPost, "/v1/stash", []byte(`{"ids": []}`))
	// This computer: the unix socket's handler.
	sock := s.UnixHandler(nil)
	w = httptest.NewRecorder()
	sock.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/stash", strings.NewReader(`{"ids": []}`)))
	if w.Code != http.StatusNoContent || taken() {
		t.Errorf("give back on the unix socket: %d, taken %v", w.Code, taken())
	}
	// The receiver.
	take()
	if code, _ := asDevice(s, devices.Device{Name: receiver.Name, Scope: access.Act}, http.MethodPost, "/v1/stash", []byte(`{"ids": []}`)); code != http.StatusNoContent || taken() {
		t.Errorf("give back from the receiver: %d", code)
	}
}

// A take the receiver stopped repeating (quiet for longer than stashTTL)
// hides nothing from the giver, even before the expiry watch gives the
// agents back.
func TestMagicStaleTakeHidesNothing(t *testing.T) {
	reg := &devices.Registry{Path: filepath.Join(t.TempDir(), "devices.json"), Files: filestore.JSON{}}
	giver, _ := reg.Board("aa:01", "wall-panel", "1.0.0")
	receiver, _ := reg.Board("aa:02", "small-board", "1.0.0")
	reg.SetMotion(receiver.Name, true)
	if err := reg.SetMagic(devices.Magic{On: true, Giver: giver.Name, Receiver: receiver.Name}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: store.New(nil, "test deck", "0.0.0"), Devices: reg}
	st := model.State{Agents: []model.Agent{{ID: "a1", Slot: 0}, {ID: "a2", Slot: 1}}}
	if !s.setStash(receiver.Name, []string{"a1"}) {
		t.Fatal("nothing taken")
	}
	if v := s.DeckModel().View(st, giver.Name); !v.Magic.Taken || len(v.Agents) != 1 {
		t.Fatalf("fresh take: %+v %d agents", v.Magic, len(v.Agents))
	}
	s.held.mu.Lock()
	s.held.at = time.Now().Add(-stashTTL - time.Second)
	s.held.mu.Unlock()
	if v := s.DeckModel().View(st, giver.Name); v.Magic.Taken || len(v.Agents) != 2 {
		t.Errorf("stale take: %+v %d agents", v.Magic, len(v.Agents))
	}
}
