package firmware

import (
	"errors"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
)

// The image file is closed when a flash ends, however it ends: written,
// refused by the board, the port not let go of, or cancelled.
func TestFlashClosesTheImage(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(r *rig)
		want  string
	}{
		{"done", func(*rig) {}, JobDone},
		{"board silent", func(r *rig) { r.hw.fl.err = flasher.ErrNoBootloader }, JobFailed},
		{"port not free", func(r *rig) { r.hw.holdErr = errors.New("the deck didn't let go of the port") }, JobFailed},
		{"cancelled", func(r *rig) { r.hw.fl.block = true }, JobCancelled},
	} {
		r := newRig()
		c.setup(r)
		job := r.svc.Start(Plan{Job: Job{Kind: "flash"}, Flash: &Flash{Port: port, Image: Image{Path: "/data/full.bin"}}})
		if c.want == JobCancelled {
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if j, _ := r.jobs.Get(job.ID); j.Stage == "write" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s: never wrote", c.name)
				}
			}
			if opened, closed := r.hw.openFiles(); opened != 1 || closed != 0 {
				t.Errorf("%s: closed while writing: %d opened, %d closed", c.name, opened, closed)
			}
			r.jobs.Cancel(job.ID)
		}
		if end := r.wait(t, job.ID); end.State != c.want {
			t.Fatalf("%s: %+v", c.name, end)
		}
		if opened, closed := r.hw.openFiles(); opened != 1 || closed != 1 {
			t.Errorf("%s: %d opened, %d closed", c.name, opened, closed)
		}
	}
}
