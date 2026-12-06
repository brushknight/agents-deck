package server

import (
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/teams"
)

const gardenTeams = `{"version": 1, "root": "a1", "teams": [{"name": "Garden app", "project": "garden-app", "lead": "b2", "members": ["c3", "d4"]}], "reportsTo": {}}`

// teamServer is newTestServer with a team book, the way the daemon wires it.
func teamServer(t *testing.T) *Server {
	t.Helper()
	s, _ := newTestServer()
	book, err := teams.Open("")
	if err != nil {
		t.Fatal(err)
	}
	s.Teams = book
	return s
}

func TestTeamsAPI(t *testing.T) {
	s := teamServer(t)
	h := s.UnixHandler(nil)
	if w := do(h, "GET", "/v1/teams", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"version":1`) {
		t.Fatalf("empty team file: %d %s", w.Code, w.Body)
	}
	for body, want := range map[string]string{
		`not json`:                      "body must be the team file",
		`{"version": 1, "extra": true}`: "body must be the team file",
		`{"version": 1, "reportsTo": {"a1": "b2", "b2": "a1"}}`:                                                                     "loop",
		`{"version": 1, "teams": [{"name": "x", "lead": "a1", "members": ["c3"]}, {"name": "y", "lead": "b2", "members": ["c3"]}]}`: "two parents",
	} {
		w := do(h, "PUT", "/v1/teams", body, nil)
		if w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("PUT %s: %d %s, want 400 with %q", body, w.Code, w.Body, want)
		}
	}
	if w := do(h, "PUT", "/v1/teams", gardenTeams, nil); w.Code != 204 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	if w := do(h, "GET", "/v1/teams", "", nil); !strings.Contains(w.Body.String(), `"lead":"b2","members":["c3","d4"]`) {
		t.Errorf("read back: %s", w.Body)
	}
}

func TestTeamsScope(t *testing.T) {
	s := teamServer(t)
	h := s.DeviceHandler()
	if c := do(h, "GET", "/v1/teams", "", map[string]string{"Device": "viewer"}).Code; c != 200 {
		t.Errorf("view reads the team file: %d", c)
	}
	if c := do(h, "PUT", "/v1/teams", gardenTeams, map[string]string{"Device": "panel"}).Code; c != 403 {
		t.Errorf("act changes the team file: %d", c)
	}
	if c := do(h, "PUT", "/v1/teams", gardenTeams, map[string]string{"Device": "boss"}).Code; c != 204 {
		t.Errorf("admin can't change the team file: %d", c)
	}
	s.Teams = nil
	if c := do(s.UnixHandler(nil), "PUT", "/v1/teams", gardenTeams, nil).Code; c != 501 {
		t.Errorf("no team book: %d", c)
	}
}
