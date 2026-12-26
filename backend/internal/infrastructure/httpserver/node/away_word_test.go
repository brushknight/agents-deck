package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The screens' contract (testdata/ui/machines.json, which the web, the
// Flutter deck and the boards check their tiles against) says the
// service's word for a machine that can't be reached.
func TestAwayWordInTheUIContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "testdata", "ui", "machines.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct{ Away string }
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if c.Away != AwayWord {
		t.Errorf("testdata/ui/machines.json says %q, node.AwayWord is %q", c.Away, AwayWord)
	}
}
