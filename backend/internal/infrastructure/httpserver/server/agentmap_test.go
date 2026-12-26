package server

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
)

func getMap(t *testing.T, s *Server) agentmap.Map {
	t.Helper()
	code, out := as(s, "local", "GET", "/v1/map", "")
	var m agentmap.Map
	if err := json.Unmarshal([]byte(out), &m); err != nil || code != 200 {
		t.Fatalf("map: %d %s", code, out)
	}
	return m
}

func TestMapAPI(t *testing.T) {
	s := linksDeck(t)
	s.Positions, _ = agentmap.Open("", "")
	s.Links.Link("mid", "low1")
	s.Links.Link("mid", "peer")
	m := getMap(t, s)
	if got := fmt.Sprint(m.Lines); got != "[[low1 mid] [mid peer]]" {
		t.Errorf("lines: %s", got)
	}
	// A read shows every tile where it goes, and saves none (decision 5):
	// the deck places agents as they join.
	if len(m.Nodes) != 7 || len(s.Positions.Spots()) != 0 || m.Traffic == nil {
		t.Errorf("nodes %d, spots %d, traffic %v", len(m.Nodes), len(s.Positions.Spots()), m.Traffic)
	}
	s.MapService().Place()
	if got := getMap(t, s); len(s.Positions.Spots()) != 7 || fmt.Sprint(got.Nodes) != fmt.Sprint(m.Nodes) {
		t.Errorf("placed: spots %d, nodes %v, the read showed %v", len(s.Positions.Spots()), got.Nodes, m.Nodes)
	}
	// A drag is kept; act scope may move tiles, view may not.
	if code, out := as(s, "local", "PUT", "/v1/map/positions", `{"nodes": {"low1": {"x": 1500, "y": 900}}}`); code != 204 {
		t.Fatalf("PUT: %d %s", code, out)
	}
	for _, n := range getMap(t, s).Nodes {
		if n.ID == "low1" && (n.X < 1400 || n.Y < 800) {
			t.Errorf("drag lost: %+v", n)
		}
	}
	if code, _ := asDevice(s, devices.Device{Name: "panel", Scope: access.Act}, "PUT", "/v1/map/positions", []byte(`{"zoom": 2}`)); code != 204 {
		t.Errorf("act scope: %d", code)
	}
	if code, _ := asDevice(s, devices.Device{Name: "viewer", Scope: access.View}, "PUT", "/v1/map/positions", []byte(`{"zoom": 2}`)); code != 403 {
		t.Errorf("view scope: %d", code)
	}
	for _, body := range []string{`{"nodes": {"low1": {"x": 9e9, "y": 0}}}`, `{"view": "Desk"}`, `{"zoom": 99}`} {
		if code, _ := as(s, "local", "PUT", "/v1/map/positions", body); code != 400 {
			t.Errorf("%s: %d", body, code)
		}
	}
	// Removing an agent from the deck takes its spot (main.go wires the
	// store's hook the same way).
	s.Store.Removed = s.Positions.Remove
	s.Store.Remove("low2")
	if _, ok := s.Positions.Spots()["low2"]; ok {
		t.Error("low2's spot kept after it was removed")
	}
	// Without positions: tiles at 0, 0 and moves refused.
	s.Positions = nil
	if m := getMap(t, s); len(m.Lines) != 2 {
		t.Errorf("no positions: %+v", m)
	}
	if code, _ := as(s, "local", "PUT", "/v1/map/positions", `{}`); code != 501 {
		t.Errorf("no positions PUT: %d", code)
	}
}
