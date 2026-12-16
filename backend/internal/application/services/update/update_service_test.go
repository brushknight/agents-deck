package update

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/updateapply"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/updatecheck"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/updateget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/installer"
	fwsvc "github.com/brushknight/agents-deck/backend/internal/application/services/firmware"
	updaterule "github.com/brushknight/agents-deck/backend/internal/domain/update"
)

// fakeInstaller records every call, in order. It never installs anything.
type fakeInstaller struct {
	mu          sync.Mutex
	st          installer.State
	calls       []string
	checkErr    error
	downloadErr error
	applyErr    error
	ready       installer.State // what Download makes the state
	hold        chan struct{}   // set: Download waits for it to close
}

func (f *fakeInstaller) did(c string) { f.calls = append(f.calls, c) }

func (f *fakeInstaller) State() installer.State { f.mu.Lock(); defer f.mu.Unlock(); return f.st }
func (f *fakeInstaller) Check(context.Context) (installer.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("check")
	return f.st, f.checkErr
}
func (f *fakeInstaller) Download(context.Context) (installer.State, error) {
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("download")
	if f.downloadErr != nil {
		return f.st, f.downloadErr
	}
	f.st = f.ready
	return f.st, nil
}
func (f *fakeInstaller) Apply(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did("apply")
	return f.applyErr
}
func (f *fakeInstaller) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, " ")
}

type memConfig struct {
	mu  sync.Mutex
	cfg map[string]any
}

func (m *memConfig) Read() map[string]any { m.mu.Lock(); defer m.mu.Unlock(); return maps.Clone(m.cfg) }
func (m *memConfig) Broken() error        { return nil }
func (m *memConfig) Edit(fn func(map[string]any) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fn(m.cfg)
}
func (m *memConfig) set(k string, v any) { m.mu.Lock(); m.cfg[k] = v; m.mu.Unlock() }

type rig struct {
	s       *Service
	inst    *fakeInstaller
	none    bool // no updater at all
	cfg     *memConfig
	jobs    *fwsvc.Jobs
	bg      sync.WaitGroup
	catalog int
	key     bool
	mu      sync.Mutex
}

var now = time.Date(2026, 12, 16, 9, 30, 0, 0, time.FixedZone("x", 3600))

func newRig(st installer.State) *rig {
	r := &rig{inst: &fakeInstaller{st: st, ready: installer.State{State: updaterule.StateReady, Current: "0.7.0", Version: "0.8.0", Install: "app"}},
		cfg: &memConfig{cfg: map[string]any{}}, jobs: fwsvc.NewJobs(time.Now), key: true}
	r.s = NewService(Deps{
		Installer: func() installer.Installer {
			if r.none {
				return nil
			}
			return r.inst
		},
		Current:    func() (string, string) { return "0.7.0", "source" },
		Config:     r.cfg,
		Jobs:       r.jobs,
		ReleaseKey: func() bool { return r.key },
		Catalogue:  func(context.Context) { r.mu.Lock(); r.catalog++; r.mu.Unlock() },
		Background: func(fn func()) { r.bg.Add(1); go func() { defer r.bg.Done(); fn() }() },
		Now:        func() time.Time { return now },
	})
	return r
}

func (r *rig) wait(t *testing.T, id string) fwsvc.Job {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if j, ok := r.jobs.Get(id); ok && j.State != fwsvc.JobRunning {
			return j
		}
	}
	t.Fatalf("job %s still running", id)
	return fwsvc.Job{}
}

func refusal(t *testing.T, err error) (int, string) {
	t.Helper()
	var no *apperrors.Refusal
	if !errors.As(err, &no) {
		t.Fatalf("not a refusal: %v", err)
	}
	return no.Status, no.Reason
}

func available() installer.State {
	return installer.State{State: updaterule.StateAvailable, Current: "0.7.0", Version: "0.8.0", Install: "app"}
}

// The page: the updater's state first, then the mode, when it last looked
// (absent before a check), the release key and an install that runs.
func TestGetShape(t *testing.T) {
	r := newRig(available())
	v, _ := r.s.Get(context.Background(), updateget.UpdateGetQuery{})
	b, _ := json.Marshal(v)
	want := `{"state":"available","current":"0.7.0","version":"0.8.0","install":"app","mode":"notify","releaseKey":true}`
	if string(b) != want {
		t.Errorf("page:\n%s\nwant\n%s", b, want)
	}
	r.key = false
	v, _ = r.s.Get(context.Background(), updateget.UpdateGetQuery{})
	if b, _ = json.Marshal(v); !strings.Contains(string(b), `"releaseKey":false`) {
		t.Errorf("no release key: %s", b)
	}
	if r.inst.log() != "" {
		t.Errorf("the page asked the network: %s", r.inst.log())
	}
}

// The mode is config.json's "updates"; anything else reads as notify.
func TestMode(t *testing.T) {
	r := newRig(available())
	for stored, want := range map[any]string{nil: "notify", "auto": "auto", "off": "off", "notify": "notify", "weekly": "notify", true: "notify"} {
		r.cfg.set("updates", stored)
		if got := r.s.Mode(); got != want {
			t.Errorf("%v: %s, want %s", stored, got, want)
		}
	}
}

// Without an updater the page says so, with this copy's version and
// install, and the commands are 501 and touch nothing.
func TestNoUpdater(t *testing.T) {
	r := newRig(available())
	r.none = true
	v, _ := r.s.Get(context.Background(), updateget.UpdateGetQuery{})
	if v.State.State != updaterule.StateDisabled || v.Current != "0.7.0" || v.State.Install != "source" || v.Message != "This service can't update itself." {
		t.Errorf("state: %+v", v.State)
	}
	_, err := r.s.Check(context.Background(), updatecheck.UpdateCheckCommand{})
	if c, m := refusal(t, err); c != 501 || m != "this service can't update itself" {
		t.Errorf("check: %d %s", c, m)
	}
	_, err = r.s.Apply(context.Background(), updateapply.UpdateApplyCommand{})
	if c, m := refusal(t, err); c != 501 || m != "this service can't update itself" {
		t.Errorf("apply: %d %s", c, m)
	}
	if !v.Checked.IsZero() || r.inst.log() != "" {
		t.Errorf("checked %v, calls %s", v.Checked, r.inst.log())
	}
}

// A check answers once the release is read, then downloads it in the
// background, never installs it; when it last looked is kept, in UTC.
func TestCheckDownloadsNeverInstalls(t *testing.T) {
	r := newRig(available())
	v, err := r.s.Check(context.Background(), updatecheck.UpdateCheckCommand{})
	if err != nil || v.State.State != updaterule.StateAvailable || !v.Checked.Equal(now) || v.Checked.Location() != time.UTC {
		t.Fatalf("check: %+v %v", v, err)
	}
	r.bg.Wait()
	if got := r.inst.log(); got != "check check download" {
		t.Errorf("calls: %s", got)
	}
	if r.catalog != 1 {
		t.Errorf("the boards' firmware list read %d times with the check", r.catalog)
	}
}

// A check that can't reach the releases is 502 with the reason, and still
// counts as looking.
func TestCheckFails(t *testing.T) {
	r := newRig(available())
	r.inst.checkErr = errors.New("made-up outage")
	_, err := r.s.Check(context.Background(), updatecheck.UpdateCheckCommand{})
	if c, m := refusal(t, err); c != 502 || m != "couldn't reach the releases: made-up outage" {
		t.Errorf("check: %d %s", c, m)
	}
	r.bg.Wait()
	if v, _ := r.s.Get(context.Background(), updateget.UpdateGetQuery{}); !v.Checked.Equal(now) {
		t.Errorf("checked: %v", v.Checked)
	}
	if got := r.inst.log(); got != "check" {
		t.Errorf("calls: %s", got)
	}
}

// What install refuses, and why, before it runs anything.
func TestApplyRefused(t *testing.T) {
	for _, c := range []struct {
		st   installer.State
		code int
		msg  string
	}{
		{installer.State{State: updaterule.StateDisabled, Message: "built from source"}, 409, "built from source"},
		{installer.State{State: updaterule.StateDisabled}, 409, updaterule.ErrNoReleaseKey.Error()},
		{installer.State{State: updaterule.StateAvailable, Version: "0.8.0", Install: updaterule.KindDeb, Message: "update with apt"}, 409, "update with apt"},
		{installer.State{State: updaterule.StateAvailable, Version: "0.8.0", Install: updaterule.KindZip, Message: "download the zip"}, 409, "download the zip"},
		{installer.State{State: updaterule.StateNone, Version: "0.7.0", Install: "app"}, 409, "agents deck is up to date"},
	} {
		r := newRig(c.st)
		_, err := r.s.Apply(context.Background(), updateapply.UpdateApplyCommand{})
		if code, msg := refusal(t, err); code != c.code || msg != c.msg {
			t.Errorf("%+v: %d %s", c.st, code, msg)
		}
		if r.inst.log() != "" || len(r.jobs.List()) != 0 {
			t.Errorf("%+v: calls %q, jobs %v", c.st, r.inst.log(), r.jobs.List())
		}
	}
}

// Install downloads and checks the release first, then installs it, as a
// job; a download that fails installs nothing.
func TestApplyDownloadsFirst(t *testing.T) {
	r := newRig(available())
	j, err := r.s.Apply(context.Background(), updateapply.UpdateApplyCommand{})
	if err != nil || j.Kind != "app-update" || j.Version != "0.8.0" || j.Message != "Downloading the update" {
		t.Fatalf("apply: %+v %v", j, err)
	}
	done := r.wait(t, j.ID)
	if done.State != fwsvc.JobDone || done.Stage != "install" || done.Percent != 100 || done.Version != "0.8.0" ||
		done.Message != "Installing 0.8.0. The service and the app restart in a moment; agents keep running." ||
		len(done.Steps) != 1 || done.Steps[0] != "Downloaded and checked 0.8.0" {
		t.Errorf("job: %+v", done)
	}
	if got := r.inst.log(); got != "download apply" {
		t.Errorf("calls: %s", got)
	}

	r = newRig(available())
	r.inst.downloadErr = errors.New("the checksum doesn't match")
	j, _ = r.s.Apply(context.Background(), updateapply.UpdateApplyCommand{})
	if done := r.wait(t, j.ID); done.State != fwsvc.JobFailed {
		t.Errorf("job: %+v", done)
	}
	if got := r.inst.log(); got != "download" {
		t.Errorf("a failed download still installed: %s", got)
	}
}

// An install that runs is the answer to a second one, and the page names it.
func TestApplyOnceAtATime(t *testing.T) {
	r := newRig(available())
	block := make(chan struct{})
	j := r.jobs.Start(fwsvc.Job{Kind: "app-update", Version: "0.8.0"}, func(ctx context.Context, _ func(func(*fwsvc.Job))) error {
		<-block
		return nil
	})
	defer close(block)
	again, err := r.s.Apply(context.Background(), updateapply.UpdateApplyCommand{})
	if err != nil || again.ID != j.ID {
		t.Errorf("second install: %+v %v", again, err)
	}
	if v, _ := r.s.Get(context.Background(), updateget.UpdateGetQuery{}); v.Job != j.ID {
		t.Errorf("page job: %q", v.Job)
	}
	if r.inst.log() != "" {
		t.Errorf("calls: %s", r.inst.log())
	}
}

// slowJobs is the job book with a pause after each look for a running
// job, so a look and a start done as two steps would let others in.
type slowJobs struct{ *fwsvc.Jobs }

func (j slowJobs) Running(match func(fwsvc.Job) bool) (fwsvc.Job, bool) {
	got, ok := j.Jobs.Running(match)
	time.Sleep(2 * time.Millisecond)
	return got, ok
}

// Installs asked at the same time make one job: all 24 get it, and the
// release is downloaded and installed once.
func TestApplyAtTheSameTime(t *testing.T) {
	r := newRig(available())
	d := r.s.d
	d.Jobs = slowJobs{r.jobs}
	r.s = NewService(d)
	r.inst.hold = make(chan struct{})
	const n = 24
	var (
		wg   sync.WaitGroup
		go_  = make(chan struct{})
		ids  = make([]string, n)
		errs = make([]error, n)
	)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-go_
			j, err := r.s.Apply(context.Background(), updateapply.UpdateApplyCommand{})
			ids[i], errs[i] = j.ID, err
		}()
	}
	close(go_)
	wg.Wait()
	for i := range n {
		if errs[i] != nil || ids[i] == "" || ids[i] != ids[0] {
			t.Fatalf("apply %d: %q %v (first %q)", i, ids[i], errs[i], ids[0])
		}
	}
	jobs := 0
	for _, j := range r.jobs.List() {
		if j.Kind == JobKind {
			jobs++
		}
	}
	if jobs != 1 {
		t.Errorf("%d install jobs, want 1", jobs)
	}
	close(r.inst.hold)
	if j := r.wait(t, ids[0]); j.State != fwsvc.JobDone {
		t.Errorf("job: %+v", j)
	}
	if got := r.inst.log(); got != "download apply" {
		t.Errorf("calls: %s", got)
	}
}

// The daily check: off never asks, notify downloads, auto installs once
// it is downloaded; notify-only installs and a release with a message are
// never downloaded.
func TestRun(t *testing.T) {
	for _, c := range []struct {
		mode string
		st   installer.State
		want string
	}{
		{"off", available(), ""},
		{"notify", available(), "check download"},
		{"auto", available(), "check download apply"},
		{"auto", installer.State{State: updaterule.StateAvailable, Version: "0.8.0", Install: updaterule.KindDeb}, "check"},
		{"auto", installer.State{State: updaterule.StateAvailable, Version: "0.8.0", Install: "app", Message: "move the app"}, "check"},
		{"auto", installer.State{State: updaterule.StateNone, Version: "0.7.0", Install: "app"}, "check"},
	} {
		r := newRig(c.st)
		r.cfg.set("updates", c.mode)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { r.s.Run(ctx, time.Millisecond, time.Hour); close(done) }()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && r.inst.log() != c.want; time.Sleep(2 * time.Millisecond) {
		}
		time.Sleep(20 * time.Millisecond)
		cancel()
		<-done
		if got := r.inst.log(); got != c.want {
			t.Errorf("%s %+v: %q, want %q", c.mode, c.st, got, c.want)
		}
	}
}
