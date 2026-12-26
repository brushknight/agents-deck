package firmware

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardinstall"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/boardupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildadd"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/buildremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/jobcancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portfile"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portflash"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/portinstall"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// fakeDesk counts the checks it was asked to make and answers plan.
type fakeDesk struct {
	mu    sync.Mutex
	calls int
	plan  Plan
	err   error
}

func (d *fakeDesk) seen() { d.mu.Lock(); d.calls++; d.mu.Unlock() }
func (d *fakeDesk) PortFlash(context.Context, portflash.PortFlashCommand) (Plan, error) {
	d.seen()
	return d.plan, d.err
}
func (d *fakeDesk) BoardUpdate(context.Context, boardupdate.BoardUpdateCommand) (Plan, error) {
	d.seen()
	return d.plan, d.err
}
func (d *fakeDesk) BoardInstall(context.Context, boardinstall.BoardInstallCommand) (Plan, error) {
	d.seen()
	return d.plan, d.err
}
func (d *fakeDesk) PortInstall(context.Context, portinstall.PortInstallCommand) (Plan, error) {
	d.seen()
	return d.plan, d.err
}
func (d *fakeDesk) BoardFile(context.Context, boardfile.BoardFileCommand) (any, error) {
	d.seen()
	return "kept", d.err
}
func (d *fakeDesk) PortFile(context.Context, portfile.PortFileCommand) (any, error) {
	d.seen()
	return "kept", d.err
}
func (d *fakeDesk) BuildAdd(context.Context, buildadd.BuildAddCommand) (any, error) {
	d.seen()
	return "added", d.err
}
func (d *fakeDesk) BuildRemove(context.Context, buildremove.BuildRemoveCommand) ([]string, error) {
	d.seen()
	return []string{"0.3.0"}, d.err
}

type spyAudit struct {
	mu    sync.Mutex
	lines []string
}

func (a *spyAudit) Command(_ context.Context, by access.Caller, action string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := by.String() + " " + action
	if err != nil {
		s += ": " + err.Error()
	}
	a.lines = append(a.lines, s)
}

// send sends m on b with result R, the way the management API does.
func sendAs[M bus.Message, R any](b *bus.Bus, m M) error {
	_, err := bus.Send[M, R](context.Background(), b, m)
	return err
}

// every firmware command, sent as by.
func everyCommand(b *bus.Bus, by access.Caller) map[string]error {
	return map[string]error{
		"POST /admin/v1/ports/p1/flash":               sendAs[portflash.PortFlashCommand, Job](b, portflash.PortFlashCommand{Port: "p1", Caller: by}),
		"POST /admin/v1/devices/d1/update":            sendAs[boardupdate.BoardUpdateCommand, Job](b, boardupdate.BoardUpdateCommand{Device: "d1", Caller: by}),
		"POST /admin/v1/devices/d1/install-file":      sendAs[boardinstall.BoardInstallCommand, Job](b, boardinstall.BoardInstallCommand{Device: "d1", Caller: by}),
		"POST /admin/v1/ports/p1/install-file":        sendAs[portinstall.PortInstallCommand, Job](b, portinstall.PortInstallCommand{Port: "p1", Caller: by}),
		"POST /admin/v1/devices/d1/firmware-file":     sendAs[boardfile.BoardFileCommand, any](b, boardfile.BoardFileCommand{Device: "d1", Caller: by}),
		"POST /admin/v1/ports/p1/firmware-file":       sendAs[portfile.PortFileCommand, any](b, portfile.PortFileCommand{Port: "p1", Caller: by}),
		"POST /admin/v1/firmware/builds":              sendAs[buildadd.BuildAddCommand, any](b, buildadd.BuildAddCommand{Caller: by}),
		"DELETE /admin/v1/firmware/builds/t4s3/0.3.0": sendAs[buildremove.BuildRemoveCommand, []string](b, buildremove.BuildRemoveCommand{Board: "t4s3", Version: "0.3.0", Caller: by}),
		"POST /admin/v1/jobs/j1/cancel":               sendAs[jobcancel.JobCancelCommand, struct{}](b, jobcancel.JobCancelCommand{Job: "j1", Caller: by}),
	}
}

func commandRig() (*rig, *fakeDesk, *spyAudit, *bus.Bus) {
	r := newRig()
	desk := &fakeDesk{plan: Plan{Job: Job{Kind: "board-update"}, OTA: &OTA{Device: "d1"}}}
	r.hw.ota = func(ctx context.Context, up Progress) error { return nil }
	r.svc = NewService(r.jobs, r.cat, desk, r.hw)
	audit := &spyAudit{}
	b := bus.New(nil, audit, nil)
	Register(b, r.svc)
	return r, desk, audit, b
}

// Every firmware command needs admin and works on this computer only.
func TestFirmwareCommandsAreLocal(t *testing.T) {
	_, _, _, b := commandRig()
	msgs := b.Messages()
	if len(msgs) != 9 {
		t.Fatalf("%d commands", len(msgs))
	}
	for _, m := range msgs {
		if m.Surface() != access.Local || m.Need() != access.Admin || !strings.Contains(m.Name(), " /admin/v1/") {
			t.Errorf("%s: %s, %s", m.Name(), m.Surface(), m.Need())
		}
		if _, ok := m.(bus.Acted); !ok && strings.Contains(m.Name(), "{") {
			t.Errorf("%s: its audit action doesn't fill its path", reflect.TypeOf(m))
		}
	}
}

// From the network, even with admin, nothing runs and each refusal is one
// audit line; a caller on this computer that holds less than admin is
// refused the same way.
func TestFirmwareCommandsRefused(t *testing.T) {
	for _, by := range []access.Caller{
		access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(access.Admin, access.Network),
		access.Caller{Kind: access.KindToken, Name: "ci"}.Holding(access.Admin, access.Network),
		access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local),
		{},
	} {
		r, desk, audit, b := commandRig()
		for action, err := range everyCommand(b, by) {
			var refused *bus.RefusedError
			if !errors.As(err, &refused) || !errors.Is(err, apperrors.ErrLocalOnly) && !errors.Is(err, apperrors.ErrForbidden) {
				t.Errorf("%s as %+v: %v", action, by, err)
			}
			n := 0
			for _, l := range audit.lines {
				if strings.HasPrefix(l, by.String()+" "+action+": ") {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s as %s: %d audit lines", action, by, n)
			}
		}
		if len(audit.lines) != 9 || desk.calls != 0 || len(r.jobs.List()) != 0 {
			t.Errorf("as %s: %d lines, %d checks, %d jobs", by, len(audit.lines), desk.calls, len(r.jobs.List()))
		}
	}
}

// On this computer, each command makes its checks and runs; a check's
// refusal comes back as it is, and nothing starts.
func TestFirmwareCommandsRun(t *testing.T) {
	r, desk, audit, b := commandRig()
	local := access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
	errs := everyCommand(b, local)
	for action, err := range errs {
		if action == "POST /admin/v1/jobs/j1/cancel" {
			var no *apperrors.Refusal
			if !errors.As(err, &no) || no.Status != 409 || no.Reason != "that job isn't running" {
				t.Errorf("cancel: %v", err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", action, err)
		}
	}
	if desk.calls != 8 || len(r.jobs.List()) != 4 || len(audit.lines) != 9 {
		t.Fatalf("%d checks, %d jobs, %d lines", desk.calls, len(r.jobs.List()), len(audit.lines))
	}
	desk.err = apperrors.InTheWay(409, "the board is already updating", "j9")
	_, err := bus.Send[boardupdate.BoardUpdateCommand, Job](context.Background(), b, boardupdate.BoardUpdateCommand{Device: "d1", Caller: local})
	var no *apperrors.Refusal
	if !errors.As(err, &no) || !no.WithJob || no.Job != "j9" || no.Status != 409 || len(r.jobs.List()) != 4 {
		t.Fatalf("refused: %v", err)
	}
	// A running job is cancelled by its command.
	hold := make(chan struct{})
	j := r.jobs.Start(Job{Kind: "flash"}, func(ctx context.Context, up Progress) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-hold:
			return nil
		}
	})
	if _, err := bus.Send[jobcancel.JobCancelCommand, struct{}](context.Background(), b, jobcancel.JobCancelCommand{Job: j.ID, Caller: local}); err != nil {
		t.Fatal(err)
	}
	if end := r.wait(t, j.ID); end.State != JobCancelled {
		t.Errorf("%+v", end)
	}
	close(hold)
}
