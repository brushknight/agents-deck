package tmux

import "testing"

func TestParseScreen(t *testing.T) {
	s, err := parseScreen("120 3 4 2\n\x1b[32mone\x1b[0m\ntwo\n> \nextra")
	if err != nil {
		t.Fatal(err)
	}
	if s.Cols != 120 || s.Rows != 3 || s.CursorX != 4 || s.CursorY != 2 || len(s.Lines) != 3 || s.Lines[0] != "\x1b[32mone\x1b[0m" {
		t.Fatalf("%+v", s)
	}
	if _, err := parseScreen("no size"); err == nil {
		t.Fatal("a screen without its size")
	}
}

func TestAgentSessionsOnlyTheDecks(t *testing.T) {
	got := agentSessions(map[string]bool{"a-k3f9a2": true, "work": true, "a-": true, "notes-a-x": true, "a-x.y": true})
	if len(got) != 1 || got[0] != "k3f9a2" {
		t.Errorf("%v", got)
	}
}
