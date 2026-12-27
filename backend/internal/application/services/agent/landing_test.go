package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// While a handover lands in a repository, no agent starts there by any
// path; the handover's own start goes through; after it, all do.
func TestNoStartWhileAHandoverLands(t *testing.T) {
	l, srv, _ := newLifecycle(t)
	dir := t.TempDir()
	l.Landing = &Landing{}
	l.FolderKey = func(string) string { return "repo" } // every folder in the same repository
	release, ok := l.Landing.Hold("repo")
	if !ok {
		t.Fatal("not held")
	}
	if _, ok := l.Landing.Hold("repo"); ok {
		t.Fatal("held twice")
	}
	l.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-c1aude"), SessionID: sessA,
		A: model.Agent{ID: "c1aude", Tool: "claude", Status: model.Exited, Cwd: dir}})
	l.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-she11a"), A: model.Agent{ID: "she11a", Tool: "shell", Status: model.Exited, Cwd: dir, Lost: true}})

	if _, err := l.Create(controller.CreateOpts{Dir: dir}); !errors.Is(err, ErrLanding) {
		t.Errorf("start: %v", err)
	}
	if err := l.Resume("c1aude"); !errors.Is(err, ErrLanding) {
		t.Errorf("resume: %v", err)
	}
	if _, err := l.StartResumed(sessA, dir, "", "", "", acctHome, ""); !errors.Is(err, ErrLanding) {
		t.Errorf("start resumed: %v", err)
	}
	if r := l.Restore("she11a"); len(r) != 1 || r[0].Error != ErrLanding.Error() {
		t.Errorf("restore: %+v", r)
	}
	if e, _ := l.Store.Get("she11a"); !e.A.Lost {
		t.Error("a held-back agent is no longer lost: auto-restore wouldn't try it again")
	}
	if ErrLanding.Error() != "a handover is landing in this repository: try again in a minute" {
		t.Errorf("message: %q", ErrLanding.Error())
	}
	if _, err := l.StartArrived(sessA, dir, "", "", "", acctHome, ""); err != nil {
		t.Errorf("the handover's own start: %v", err)
	}
	release()
	if _, err := l.Create(controller.CreateOpts{Dir: dir}); err != nil {
		t.Errorf("start after: %v", err)
	}
	if r := l.Restore("she11a"); len(r) != 1 || r[0].Error != "" || !srv.Has("a-she11a") {
		t.Errorf("restore after: %+v", r)
	}
}

// Auto-restore tries an agent a landing handover held back again later,
// instead of failing it for good.
func TestAutoRestoreRetriesAfterALanding(t *testing.T) {
	l, srv, _ := newLifecycle(t)
	dir := t.TempDir()
	l.Landing = &Landing{}
	release, _ := l.Landing.Hold(dir)
	l.Store.Add(&sessions.Entry{Session: sessions.Tmux("a-she11a"), A: model.Agent{ID: "she11a", Tool: "shell", Status: model.Exited, Cwd: dir, Lost: true}})
	old := LandingRetry
	LandingRetry = 50 * time.Millisecond
	defer func() { LandingRetry = old }()
	go func() { time.Sleep(AutoRestoreSettle + 120*time.Millisecond); release() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	l.autoRestore(ctx)
	if e, _ := l.Store.Get("she11a"); e.A.Lost || !srv.Has("a-she11a") {
		t.Errorf("not restored after the landing: lost %v", e.A.Lost)
	}
}

// An account handoff doesn't stop, copy or start anything while a
// handover lands in the agent's repository.
func TestHandoffWaitsForALanding(t *testing.T) {
	l, srv, acc := newLifecycle(t)
	dir := t.TempDir()
	l.Landing = &Landing{}
	release, _ := l.Landing.Hold(dir)
	tr := "/made-up/work/projects/-made-up/" + sessA + ".jsonl"
	l.Store.Add(&sessions.Entry{Session: sessions.Tmux("pane-of-h4nd09"), SessionID: sessA, Account: "work", Transcript: tr,
		A: model.Agent{ID: "h4nd09", Tool: "claude", Status: model.Idle, Cwd: dir}})
	srv.Start("pane-of-h4nd09", dir, nil, nil)
	if _, err := l.Handoff("h4nd09", "home"); !errors.Is(err, ErrLanding) {
		t.Errorf("handoff while landing: %v", err)
	}
	if log := strings.Join(srv.log(), ", "); log != "start pane-of-h4nd09" || len(acc.copied) != 0 {
		t.Errorf("tmux %s, copied %v", log, acc.copied)
	}
	release()
	if _, err := l.Handoff("h4nd09", "home"); err != nil {
		t.Errorf("handoff after: %v", err)
	}
}
