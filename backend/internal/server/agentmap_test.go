package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/devices"
)

func getMapAs(t *testing.T, s *Server, view string) agentmap.Map {
	t.Helper()
	code, out := as(s, "local", "GET", "/v1/map?view="+view, "")
	var m agentmap.Map
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 200 {
		t.Fatalf("map: %d %s", code, out)
	}
	return m
}

func TestMapAPI(t *testing.T) {
	s := linksDeck(t)
	s.Views, _ = agentmap.OpenViews("")
	s.Links.Link("mid", "low1")
	s.Links.Link("mid", "peer")
	s.Links.Link("mid", "gone1") // not on the deck: no line
	m := getMapAs(t, s, "Wall")
	if got := fmt.Sprint(m.Lines); got != "[[mid low1] [mid peer]]" {
		t.Errorf("lines: %s", got)
	}
	if len(m.Nodes) != 7 || m.View.Name != "Wall" {
		t.Errorf("nodes %d view %+v", len(m.Nodes), m.View)
	}
	// A drag is kept; act scope may move tiles, view may not.
	if code, out := as(s, "local", "PUT", "/v1/map/views/Wall", `{"nodes": {"low1": {"x": 1500, "y": 900}}}`); code != 204 {
		t.Fatalf("PUT: %d %s", code, out)
	}
	for _, n := range getMapAs(t, s, "Wall").Nodes {
		if n.ID == "low1" && (n.X < 1400 || n.Y < 800) {
			t.Errorf("drag lost: %+v", n)
		}
	}
	if code, _ := s.Dispatch(devices.Device{Name: "panel", Scope: devices.Act}, "PUT", "/v1/map/views/Wall", []byte(`{"zoom": 2}`)); code != 204 {
		t.Errorf("act scope: %d", code)
	}
	if code, _ := s.Dispatch(devices.Device{Name: "viewer", Scope: devices.View}, "PUT", "/v1/map/views/Wall", []byte(`{"zoom": 2}`)); code != 403 {
		t.Errorf("view scope: %d", code)
	}
	for _, c := range []struct{ path, body string }{
		{"/v1/map/views/Wall", `{"nodes": {"low1": {"x": 9e9, "y": 0}}}`},
		{"/v1/map/views/Wall", `{"teams": 1}`},
	} {
		if code, _ := as(s, "local", "PUT", c.path, c.body); code != 400 {
			t.Errorf("%s %s: %d", c.path, c.body, code)
		}
	}
	if code, _ := as(s, "local", "GET", "/v1/map?view=../x", ""); code != 400 {
		t.Errorf("bad view: %d", code)
	}
	// Without a views file: positions are empty and moves refused.
	s.Views = nil
	if m := getMapAs(t, s, "Desk"); len(m.Lines) != 2 {
		t.Errorf("no views: %+v", m)
	}
	if code, _ := as(s, "local", "PUT", "/v1/map/views/Desk", `{}`); code != 501 {
		t.Errorf("no views PUT: %d", code)
	}
}

// Opening the map forgets the spots of agents gone from the deck only once
// the deck is settled (its full agent list) and no other machine is joined.
func TestMapPruneGate(t *testing.T) {
	s := linksDeck(t)
	s.Views, _ = agentmap.OpenViews("")
	open := func() {
		if code, out := as(s, "local", "GET", "/v1/map?view=Desk&open=1", ""); code != 200 {
			t.Fatalf("open: %d %s", code, out)
		}
	}
	open()
	if _, ok := s.Views.Get("Desk").Nodes["low2"]; !ok {
		t.Fatal("the open saved no spot for low2")
	}
	s.Store.Remove("low2")
	open() // not settled: low2's spot stays, it may only not be listed yet
	if _, ok := s.Views.Get("Desk").Nodes["low2"]; !ok {
		t.Error("low2 forgotten before the deck settled")
	}
	s.DeckSettled = func() bool { return true }
	open()
	if _, ok := s.Views.Get("Desk").Nodes["low2"]; ok {
		t.Error("low2 kept after the deck settled")
	}
}
