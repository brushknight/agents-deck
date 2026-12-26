package firmware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/flasher"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"
	rule "github.com/brushknight/agents-deck/backend/internal/domain/firmware"
)

// Nothing here opens a port, a file or the network: the flasher, the
// files, the port book and the releases are fakes.

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)} }

type fakeFlasher struct {
	mu     sync.Mutex
	err    error
	block  bool
	wrote  []byte
	offset uint32
}

func (f *fakeFlasher) Probe(context.Context, serialports.Info) (flasher.Chip, error) {
	return flasher.Chip{}, errors.New("not here")
}

func (f *fakeFlasher) Write(ctx context.Context, _ serialports.Info, image io.Reader, size int64, offset uint32, prog flasher.Progress) error {
	prog("connect", 0, 0)
	if f.err != nil {
		return f.err
	}
	b, _ := io.ReadAll(image)
	f.mu.Lock()
	f.wrote, f.offset = b, offset
	f.mu.Unlock()
	prog("erase", 0, size)
	prog("write", size/2, size)
	if f.block {
		<-ctx.Done()
		return ctx.Err()
	}
	prog("write", size, size)
	prog("verify", size, size)
	prog("reset", 0, 0)
	return nil
}

type fakeHardware struct {
	fl      *fakeFlasher
	files   map[string][]byte
	mu      sync.Mutex
	held    map[string]bool
	holds   int
	holdErr error
	ota     func(ctx context.Context, up Progress) error
	opened  int // image files opened
	closed  int // and closed
}

func (h *fakeHardware) Flasher() flasher.Flasher { return h.fl }
func (h *fakeHardware) Hold(_ context.Context, path string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.holdErr != nil {
		return h.holdErr
	}
	h.holds++
	h.held[path] = true
	return nil
}
func (h *fakeHardware) HandBack(path string) { h.mu.Lock(); delete(h.held, path); h.mu.Unlock() }
func (h *fakeHardware) isHeld(path string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.held[path]
}
func (h *fakeHardware) Size(path string) (int64, error) {
	b, ok := h.files[path]
	if !ok {
		return 0, errors.New("no file " + path)
	}
	return int64(len(b)), nil
}
func (h *fakeHardware) Open(path string) (io.ReadCloser, int64, error) {
	b, ok := h.files[path]
	if !ok {
		return nil, 0, errors.New("no file " + path)
	}
	h.mu.Lock()
	h.opened++
	h.mu.Unlock()
	return &imageFile{Reader: bytes.NewReader(b), h: h}, int64(len(b)), nil
}

// imageFile is an opened image; Close counts.
type imageFile struct {
	*bytes.Reader
	h *fakeHardware
}

func (f *imageFile) Close() error {
	f.h.mu.Lock()
	f.h.closed++
	f.h.mu.Unlock()
	return nil
}

func (h *fakeHardware) openFiles() (opened, closed int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.opened, h.closed
}
func (h *fakeHardware) FollowOTA(ctx context.Context, up Progress, device, board, version string) error {
	return h.ota(ctx, up)
}

type fakeReleases struct {
	mu     sync.Mutex
	cat    rule.Catalog
	err    error
	reads  int
	images map[string]string // board version -> path
}

func (r *fakeReleases) Latest(context.Context) (rule.Catalog, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	return r.cat, r.err
}
func (r *fakeReleases) Image(_ context.Context, board, version string) (string, error) {
	p, ok := r.images[board+" "+version]
	if !ok {
		return "", errors.New("doesn't match its checksum in SHA256SUMS: not using it")
	}
	return p, nil
}

type rig struct {
	clk  *clock
	jobs *Jobs
	hw   *fakeHardware
	rel  *fakeReleases
	cat  *Catalogue
	svc  *Service
	bg   sync.WaitGroup
}

func newRig() *rig {
	r := &rig{clk: newClock()}
	r.jobs = NewJobs(r.clk.now)
	r.hw = &fakeHardware{fl: &fakeFlasher{}, held: map[string]bool{}, files: map[string][]byte{
		"/data/full.bin": bytes.Repeat([]byte{0xe9}, 3<<20/2), "/data/releases/0.2.0/t4s3.bin": bytes.Repeat([]byte{0xe8}, 1024)}}
	r.rel = &fakeReleases{cat: rule.Catalog{Version: "0.2.0"}, images: map[string]string{"t4s3 0.2.0": "/data/releases/0.2.0/t4s3.bin"}}
	r.cat = NewCatalogue(func() Releases { return r.rel }, r.clk.now, func(fn func()) {
		r.bg.Add(1)
		go func() { defer r.bg.Done(); fn() }()
	})
	r.svc = NewService(r.jobs, r.cat, nil, r.hw)
	return r
}

var port = serialports.Info{Path: "/dev/cu.usbmodem9001", VID: "303a"}

func (r *rig) wait(t *testing.T, id string) Job {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if j, ok := r.jobs.Get(id); ok && j.State != JobRunning {
			return j
		}
	}
	t.Fatalf("job %s still running", id)
	return Job{}
}

// follow collects every change to job id until it ends.
func follow(t *testing.T, jobs *Jobs) (func(id string) []Job, func()) {
	ch, stop := jobs.Subscribe()
	var mu sync.Mutex
	var seen []Job
	done := make(chan struct{})
	go func() {
		defer close(done)
		for j := range ch {
			mu.Lock()
			seen = append(seen, j)
			mu.Unlock()
		}
	}()
	return func(id string) []Job {
			t.Helper()
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				mu.Lock()
				var out []Job
				for _, j := range seen {
					if j.ID == id {
						out = append(out, j)
					}
				}
				mu.Unlock()
				if len(out) > 0 && out[len(out)-1].State != JobRunning {
					return out
				}
			}
			t.Fatalf("job %s: no end seen", id)
			return nil
		}, func() {
			stop()
			close(ch)
			<-done
		}
}

// A release's image: downloaded and checked first, then the port is taken,
// written at the offset, handed back; every step is an event.
func TestFlashReleaseImage(t *testing.T) {
	r := newRig()
	events, stop := follow(t, r.jobs)
	defer stop()
	job := r.svc.Start(Plan{Job: Job{Kind: "flash", Port: "cu.usbmodem9001", Board: "t4s3", Version: "0.2.0", Stage: "download", Message: "Downloading firmware 0.2.0"},
		Flash: &Flash{Port: port, Offset: 0x10000, Image: Image{Board: "t4s3", Version: "0.2.0"}}})
	if id := strconv.FormatInt(r.clk.now().Unix()%100000, 36) + "-1"; job.State != JobRunning || job.ID != id || job.Stage != "download" {
		t.Fatalf("started: %+v", job)
	}
	got := events(job.ID)
	end := got[len(got)-1]
	if end.State != JobDone || end.Percent != 100 || r.hw.isHeld(port.Path) || r.hw.holds != 1 || r.hw.fl.offset != 0x10000 || len(r.hw.fl.wrote) != 1024 {
		t.Fatalf("end: %+v holds %d", end, r.hw.holds)
	}
	want := "Downloaded firmware 0.2.0 (0.0 MB)|Checked its signature and checksum|Board answered in install mode|Wrote the firmware|Verified what was written|Restarted the board"
	if s := strings.Join(end.Steps, "|"); s != want {
		t.Errorf("steps: %s", s)
	}
	var stages []string
	for _, j := range got {
		stages = append(stages, j.Stage+":"+strconv.Itoa(j.Percent))
	}
	if s := strings.Join(stages, " "); s != "download:0 connect:5 connect:5 erase:8 write:50 write:90 verify:97 reset:98 reset:98 reset:100" {
		t.Errorf("events: %s", s)
	}
	if !end.Started.Equal(r.clk.now()) || !end.Finished.Equal(r.clk.now()) {
		t.Errorf("times from the clock: %v %v", end.Started, end.Finished)
	}
}

// A download that fails its checksum never reaches the port.
func TestFlashChecksumFailure(t *testing.T) {
	r := newRig()
	job := r.svc.Start(Plan{Job: Job{Kind: "flash"}, Flash: &Flash{Port: port, Image: Image{Board: "t4s3", Version: "0.2.1"}}})
	end := r.wait(t, job.ID)
	if end.State != JobFailed || !strings.Contains(end.Error, "checksum") || r.hw.holds != 0 || r.hw.fl.wrote != nil {
		t.Fatalf("%+v holds %d", end, r.hw.holds)
	}
	if job.Stage != "connect" || job.Message != "Waiting for the board to answer in install mode" {
		t.Errorf("first words: %+v", job)
	}
}

// A board that never answers in install mode: the job says how to start
// it, and the port goes back.
func TestFlashBootloaderSilent(t *testing.T) {
	r := newRig()
	r.hw.fl.err = flasher.ErrNoBootloader
	job := r.svc.Start(Plan{Job: Job{Kind: "flash"}, Flash: &Flash{Port: port, Image: Image{Path: "/data/full.bin", Steps: []string{"Using full.bin"}}}})
	end := r.wait(t, job.ID)
	if end.State != JobFailed || !end.BootHelp || end.Error != flasher.ErrNoBootloader.Error() || r.hw.isHeld(port.Path) {
		t.Fatalf("%+v", end)
	}
	if end.Steps[0] != "Using full.bin" {
		t.Errorf("steps: %v", end.Steps)
	}
	r.hw.fl.err = context.DeadlineExceeded
	end = r.wait(t, r.svc.Start(Plan{Job: Job{Kind: "flash"}, Flash: &Flash{Port: port, Image: Image{Path: "/data/full.bin"}}}).ID)
	if !strings.Contains(end.Error, "hold BOOT") || end.BootHelp {
		t.Errorf("timeout: %+v", end)
	}
}

// Cancel mid-way: the write stops, the job ends cancelled, the port goes
// back; a second cancel finds nothing running.
func TestFlashCancelMidWay(t *testing.T) {
	r := newRig()
	r.hw.fl.block = true
	job := r.svc.Start(Plan{Job: Job{Kind: "flash"}, Flash: &Flash{Port: port, Image: Image{Path: "/data/full.bin"}}})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if j, _ := r.jobs.Get(job.ID); j.Stage == "write" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never wrote")
		}
	}
	if _, ok := r.jobs.Running(func(j Job) bool { return j.ID == job.ID }); !ok {
		t.Fatal("not running while it writes")
	}
	if !r.jobs.Cancel(job.ID) {
		t.Fatal("cancel refused")
	}
	end := r.wait(t, job.ID)
	if end.State != JobCancelled || end.Error != "stopped" || end.Message != "Stopped. If the board stays dark, install again." || r.hw.isHeld(port.Path) {
		t.Fatalf("%+v", end)
	}
	if r.jobs.Cancel(job.ID) || r.jobs.Cancel("nope") {
		t.Error("cancelled a job that isn't running")
	}
}

// A port Deck Link won't let go of: the job fails before writing.
func TestFlashPortNotFree(t *testing.T) {
	r := newRig()
	r.hw.holdErr = errors.New("the deck didn't let go of the port: try again in a moment")
	end := r.wait(t, r.svc.Start(Plan{Job: Job{Kind: "flash"}, Flash: &Flash{Port: port, Image: Image{Path: "/data/full.bin"}}}).ID)
	if end.State != JobFailed || end.Error != r.hw.holdErr.Error() || r.hw.fl.wrote != nil {
		t.Fatalf("%+v", end)
	}
}

// Over Wi-Fi: the steps first, then the board's own progress.
func TestOTAJob(t *testing.T) {
	r := newRig()
	r.hw.ota = func(ctx context.Context, up Progress) error {
		up(func(j *Job) { j.Percent, j.Message = 45, "The board is downloading the firmware" })
		return nil
	}
	events, stop := follow(t, r.jobs)
	defer stop()
	job := r.svc.Start(Plan{Job: Job{Kind: "board-update", Stage: "offered"}, OTA: &OTA{Device: "panel", Board: "t4s3", Version: "0.3.0", Steps: []string{"Using a build"}}})
	got := events(job.ID)
	if len(got) != 4 || got[1].Steps[0] != "Using a build" || got[2].Percent != 45 || got[3].State != JobDone {
		t.Fatalf("%+v", got)
	}
	r.hw.ota = func(ctx context.Context, up Progress) error {
		return errors.New("The board didn't take the update: no room")
	}
	end := r.wait(t, r.svc.Start(Plan{Job: Job{Kind: "board-update"}, OTA: &OTA{Device: "panel"}}).ID)
	if end.State != JobFailed || end.Error != "The board didn't take the update: no room" || len(end.Steps) != 0 {
		t.Fatalf("%+v", end)
	}
}

// Two jobs at once each keep their own progress; the list is newest first.
func TestTwoJobsAtOnce(t *testing.T) {
	r := newRig()
	release := make(chan struct{})
	a := r.jobs.Start(Job{Kind: "flash", Port: "a"}, func(ctx context.Context, up Progress) error {
		up(func(j *Job) { j.Percent = 10 })
		<-release
		return nil
	})
	r.clk.add(time.Second)
	b := r.jobs.Start(Job{Kind: "flash", Port: "b"}, func(ctx context.Context, up Progress) error {
		<-release
		return errors.New("b failed")
	})
	if a.ID == b.ID {
		t.Fatal("same id")
	}
	if j, ok := r.jobs.Running(func(j Job) bool { return j.Port == "b" }); !ok || j.ID != b.ID {
		t.Fatal("b not running")
	}
	close(release)
	if ea, eb := r.wait(t, a.ID), r.wait(t, b.ID); ea.State != JobDone || eb.State != JobFailed || eb.Error != "b failed" {
		t.Fatalf("%+v %+v", ea, eb)
	}
	if l := r.jobs.List(); len(l) != 2 || l[0].ID != b.ID {
		t.Errorf("list: %+v", l)
	}
	if _, ok := r.jobs.Running(func(Job) bool { return true }); ok {
		t.Error("a job still running")
	}
}

// Only 50 jobs are kept, the oldest finished ones go first; a running one
// never goes.
func TestJobsKeepFifty(t *testing.T) {
	r := newRig()
	hold := make(chan struct{})
	first := r.jobs.Start(Job{Kind: "flash"}, func(ctx context.Context, up Progress) error { <-hold; return nil })
	for i := 0; i < 60; i++ {
		r.clk.add(time.Second)
		r.wait(t, r.jobs.Start(Job{Kind: "flash"}, func(context.Context, Progress) error { return nil }).ID)
	}
	if n := len(r.jobs.List()); n != 50 {
		t.Errorf("kept %d", n)
	}
	if _, ok := r.jobs.Get(first.ID); !ok {
		t.Error("the running job went")
	}
	close(hold)
	r.wait(t, first.ID)
}

// The catalogue: read once, kept when a later read fails, refreshed in the
// background only when old, and forgotten on demand.
func TestCatalogue(t *testing.T) {
	r := newRig()
	if c, e := r.cat.Cached(); c != nil || e != "" {
		t.Fatal("a catalogue before any read")
	}
	r.cat.Refresh()
	r.bg.Wait()
	if c, _ := r.cat.Cached(); c == nil || c.Version != "0.2.0" || r.rel.reads != 1 {
		t.Fatalf("first refresh: %v %d", c, r.rel.reads)
	}
	r.cat.Refresh() // fresh: no read
	r.bg.Wait()
	r.rel.err = errors.New("offline")
	r.clk.add(CatalogTTL)
	r.cat.Refresh()
	r.bg.Wait()
	if c, e := r.cat.Cached(); c == nil || e != "offline" || r.rel.reads != 2 {
		t.Fatalf("kept on error: %v %q %d", c, e, r.rel.reads)
	}
	if cat, err := r.cat.Load(context.Background()); err != nil || cat.Version != "0.2.0" {
		t.Fatalf("load keeps the last: %v %v", cat, err)
	}
	r.cat.Forget()
	if c, e := r.cat.Cached(); c != nil || e != "offline" {
		t.Fatalf("forget: %v %q", c, e)
	}
	r.cat.Refresh() // read just now: Forget keeps when
	r.bg.Wait()
	if r.rel.reads != 3 {
		t.Errorf("reads: %d", r.rel.reads)
	}
	if _, err := r.cat.Load(context.Background()); err == nil || err.Error() != "offline" {
		t.Errorf("nothing to keep: %v", err)
	}
	none := NewCatalogue(func() Releases { return nil }, r.clk.now, func(func()) { t.Error("refreshed without a source") })
	none.Refresh()
	if _, err := none.Load(context.Background()); err == nil || err.Error() != "this service has no firmware catalog" {
		t.Errorf("no source: %v", err)
	}
}
