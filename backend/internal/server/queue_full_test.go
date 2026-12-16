package server

import (
	"net/http"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/queue"
)

// A full queue answers 409 with its own sentence, through the bus.
func TestQueueFullIsAConflict(t *testing.T) {
	s, _, _ := newQueueServer(t, filepath.Join(t.TempDir(), "q.json"))
	h := s.UnixHandler(nil)
	for i := 0; i < queue.MaxPerAgent; i++ {
		if code, out := queuePrompt(t, h, "busy", "task "+strconv.Itoa(i), ""); code != http.StatusAccepted {
			t.Fatalf("%d: %d %v", i, code, out)
		}
	}
	code, out := queuePrompt(t, h, "busy", "one too many", "")
	if code != http.StatusConflict || out["error"] != queue.ErrFull.Error() {
		t.Errorf("%d %v", code, out)
	}
}
