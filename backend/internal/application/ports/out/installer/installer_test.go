package installer

import (
	"encoding/json"
	"testing"
)

// The update page reads State as JSON: the keys and their order are pinned.
func TestStateJSON(t *testing.T) {
	full, _ := json.Marshal(State{State: "available", Current: "0.1.0", Version: "0.2.0", Notes: "n", Error: "e",
		Message: "m", Install: "archive", Page: "https://releases.example/tag/v0.2.0"})
	want := `{"state":"available","current":"0.1.0","version":"0.2.0","notes":"n","error":"e","message":"m","install":"archive","page":"https://releases.example/tag/v0.2.0"}`
	if string(full) != want {
		t.Errorf("full:\n%s\nwant\n%s", full, want)
	}
	if empty, _ := json.Marshal(State{}); string(empty) != `{"state":"","current":"","install":""}` {
		t.Errorf("empty: %s", empty)
	}
}
