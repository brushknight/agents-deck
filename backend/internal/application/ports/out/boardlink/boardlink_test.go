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

// The LilyGO T4-S3 still says Hello as t4s3-panel, the earlier firmware's
// type: without a release catalog the deck must still know which board that
// is. Every other type is its own board.
func TestKnownTypes(t *testing.T) {
	if got := KnownTypes("lilygo-t4-s3"); len(got) != 1 || got[0] != "t4s3-panel" {
		t.Errorf("KnownTypes(lilygo-t4-s3) = %v", got)
	}
	if got := KnownTypes("waveshare-touch-lcd-4"); got != nil {
		t.Errorf("a board that says its own name: %v", got)
	}
	for typ, board := range map[string]string{"t4s3-panel": "lilygo-t4-s3", "waveshare-touch-lcd-4": "waveshare-touch-lcd-4", "": ""} {
		if got := BoardOfType(typ); got != board {
			t.Errorf("BoardOfType(%q) = %q, want %q", typ, got, board)
		}
	}
}
