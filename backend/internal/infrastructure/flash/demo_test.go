package flash

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
)

// The demo flasher finds an ESP32-S3 with 16 MB and stops when asked.
func TestDemoProbe(t *testing.T) {
	t.Parallel()
	chip, err := Demo{}.Probe(context.Background(), serialports.Info{Path: "/dev/cu.demo-new"})
	if err != nil || chip != (flasher.Chip{Name: "ESP32-S3", MAC: "02:00:00:00:00:01", FlashSize: 16 << 20}) {
		t.Fatalf("%+v %v", chip, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Demo{}).Probe(ctx, serialports.Info{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

// The demo write goes through every stage, in order, to the end (about 15 s).
func TestDemoWrite(t *testing.T) {
	t.Parallel()
	const size = 4000
	var stages []string
	ended := map[string]bool{} // stages that reached the image's size
	err := Demo{}.Write(context.Background(), serialports.Info{}, bytes.NewReader(nil), size, 0, func(stage string, done, total int64) {
		if len(stages) == 0 || stages[len(stages)-1] != stage {
			stages = append(stages, stage)
		}
		if total == size && done == size {
			ended[stage] = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 5 || stages[0] != "connect" || stages[1] != "erase" || stages[2] != "write" || stages[3] != "verify" || stages[4] != "reset" {
		t.Fatalf("stages %v", stages)
	}
	if !ended["write"] || !ended["verify"] {
		t.Fatalf("not written and verified to the end: %v", ended)
	}
}
