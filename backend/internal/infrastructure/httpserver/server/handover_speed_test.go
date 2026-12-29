package server

// How fast a conversation crosses between two decks over real TLS on
// loopback: a long one has to move at LAN speed, not a part a second.

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
)

// speedMB is the size of the conversation the speed test moves; noise, so
// the archive is as big as the files.
const speedMB = 96

// minSpeed is the least MB/s the archive may cross loopback at (the
// fetch alone, from its first part to its last).
const minSpeed = 10.0

func TestHandoverSpeed(t *testing.T) {
	if testing.Short() {
		t.Skip("moves about 100 MB")
	}
	a, _, _, cb, folderA := handoverPair(t)
	noise := make([]byte, speedMB<<20)
	_, _ = rand.Read(noise)
	must(t, os.WriteFile(filepath.Join(cb.projects, handover.ProjectDir(cb.cwd), cb.session, "big.bin"), noise, 0o600))

	// Watch the move's progress: when the fetch starts and ends.
	var sendFrom, sendTo time.Time
	var total int64
	stop := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
			for _, p := range a.s.Moves().Progress() {
				switch {
				case p.Step == "sending" && sendFrom.IsZero():
					sendFrom = time.Now()
				case p.Step == "unpacking" && sendTo.IsZero():
					sendTo, total = time.Now(), p.Total
				}
			}
		}
	}()
	start := time.Now()
	_, err := moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: adminHere()})
	took := time.Since(start)
	close(stop)
	<-watched
	if err != nil {
		t.Fatal(err)
	}
	if sendFrom.IsZero() || sendTo.IsZero() {
		t.Fatalf("the progress never said the fetch: from %v to %v", sendFrom, sendTo)
	}
	fetch := sendTo.Sub(sendFrom)
	rate := float64(total) / (1 << 20) / fetch.Seconds()
	t.Logf("moved %d MB in %s in all; the %s archive crossed in %s: %.1f MB/s", speedMB, took.Round(time.Millisecond),
		handover.Size(total), fetch.Round(time.Millisecond), rate)
	if !raceOn && rate < minSpeed {
		t.Errorf("%.1f MB/s, want at least %.0f", rate, minSpeed)
	}
}
