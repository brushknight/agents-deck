package boardlink

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// MaxAppImage is the app slot of the released boards: the smallest ota_0 or
// ota_1 partition in their partition tables, so the deck never offers an
// image a board can't hold.
func TestMaxAppImageIsTheBoardsAppSlot(t *testing.T) {
	tables, _ := filepath.Glob("../../../../../../firmware/devices/*/idf5/*.csv")
	if len(tables) == 0 {
		t.Fatal("no partition tables under firmware/devices")
	}
	smallest := int64(-1)
	for _, f := range tables {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			cols := strings.Split(line, ",")
			if len(cols) < 5 || !strings.HasPrefix(strings.TrimSpace(cols[2]), "ota_") {
				continue
			}
			size, err := strconv.ParseInt(strings.TrimSpace(cols[4]), 0, 64)
			if err != nil {
				t.Fatalf("%s: %q: %v", f, line, err)
			}
			if smallest < 0 || size < smallest {
				smallest = size
			}
		}
	}
	if smallest != MaxAppImage {
		t.Errorf("MaxAppImage is %#x, the smallest app slot is %#x", MaxAppImage, smallest)
	}
}
