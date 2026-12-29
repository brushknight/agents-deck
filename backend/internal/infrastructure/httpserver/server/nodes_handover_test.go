package server

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agenthandover"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentrestart"
	agentsvc "github.com/brushknight/agents-deck/backend/internal/application/services/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/handover"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// moveCtl is a deck's controller for handovers and restarts, over fake
// session files in a temp folder: what the daemon does, without tmux.
type moveCtl struct {
	actCtl
	projects string // the Claude account's projects folder
	cwd      string // the agent's folder (the leaving side)
	session  string

	landing   agentsvc.Landing
	hmu       sync.Mutex
	stopped   []string
	arrived   []controller.Arriving
	dismissed []string
	restarts  []string
	moveEnds  []bool
}

func (c *moveCtl) Leaving(id string) (controller.Leaving, error) {
	c.hmu.Lock()
	gone := len(c.dismissed) > 0
	c.hmu.Unlock()
	if id != "k3f9a2" || gone {
		return controller.Leaving{}, os.ErrNotExist
	}
	return controller.Leaving{SessionID: c.session, ProjectsDir: c.projects, Cwd: c.cwd, Title: "shop api",
		Transcript: filepath.Join(c.projects, handover.ProjectDir(c.cwd), c.session+".jsonl")}, nil
}

func (c *moveCtl) MoveEnded(id string, handed bool) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	c.moveEnds = append(c.moveEnds, handed)
}

func (c *moveCtl) StopForMove(id, _ string) error {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	c.stopped = append(c.stopped, id)
	return nil
}

func (c *moveCtl) ArriveIn(string) (string, string, error) { return c.projects, "default", nil }

func (c *moveCtl) Arrive(a controller.Arriving) (string, error) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	c.arrived = append(c.arrived, a)
	return "n3w1d0", nil
}

func (c *moveCtl) StillEnded(id string) (bool, string) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	if id == "k3f9a2" && len(c.stopped) > 0 && len(c.dismissed) == 0 {
		return true, ""
	}
	return false, "the agent was taken off this deck"
}

func (c *moveCtl) HasSession(session string) bool {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	for _, a := range c.arrived {
		if a.SessionID == session {
			return true
		}
	}
	return false
}

func (c *moveCtl) Busy(string) bool { return false }

func (c *moveCtl) FolderKey(f string) string { return f }
func (c *moveCtl) Land(f string) (func(), bool) {
	return c.landing.Hold(f)
}

func (c *moveCtl) Dismiss(id string) error {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	c.dismissed = append(c.dismissed, id)
	return nil
}

func (c *moveCtl) Restart(id string, force, dry bool) model.RestartResult {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	if id != "k3f9a2" {
		return model.RestartResult{ID: id, Result: model.RestartFailed, Reason: "no such agent"}
	}
	c.restarts = append(c.restarts, id)
	return model.RestartResult{ID: id, Title: "shop api\x1b]52;c;x\a", Result: model.RestartStarted}
}

func (c *moveCtl) RestartIdle(bool) []model.RestartResult { return nil }

func (c *moveCtl) seenMoves() (stopped, dismissed []string, arrived []controller.Arriving) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	return append([]string(nil), c.stopped...), append([]string(nil), c.dismissed...), append([]controller.Arriving(nil), c.arrived...)
}

var _ controller.Mover = (*moveCtl)(nil)

// git runs git in dir for a test, with a made-up author and no global
// config.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// handoverPair: studio (a) and attic (b) over real TLS; attic runs agent
// k3f9a2 in a clone of a temp repository, with a conversation on disk
// (a transcript and a folder beside it); studio has its own clone,
// behind. It gives both controllers and studio's folder.
func handoverPair(t *testing.T) (a, b *deck, ca, cb *moveCtl, folderA string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	a, b, _, _, act := actPair(t)
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	git(t, root, "init", "--quiet", "--bare", "-b", "main", remote)
	folderB := filepath.Join(root, "attic", "shop")
	folderA = filepath.Join(root, "studio", "shop")
	git(t, root, "clone", "--quiet", remote, folderB)
	git(t, folderB, "switch", "--quiet", "-c", "main")
	must(t, os.WriteFile(filepath.Join(folderB, "a.txt"), []byte("one\n"), 0o600))
	git(t, folderB, "add", "a.txt")
	git(t, folderB, "commit", "--quiet", "-m", "one")
	git(t, folderB, "push", "--quiet", "-u", "origin", "main")
	git(t, root, "clone", "--quiet", remote, folderA)
	git(t, folderB, "switch", "--quiet", "-c", "feature")
	must(t, os.WriteFile(filepath.Join(folderB, "b.txt"), []byte("two\n"), 0o600))
	git(t, folderB, "add", "b.txt")
	git(t, folderB, "commit", "--quiet", "-m", "two")
	git(t, folderB, "push", "--quiet", "-u", "origin", "feature")
	// studio's clone has fetched it (Sync fetches only from https or ssh).
	git(t, folderA, "fetch", "--quiet")

	session := "0b6c5e7a-1f2d-4c3b-9a8e-7d6c5b4a3f21"
	cb = &moveCtl{actCtl: actCtl{mcpCtl: act.mcpCtl, question: "p1"}, projects: filepath.Join(root, "attic-claude", "projects"), cwd: folderB, session: session}
	ca = &moveCtl{actCtl: actCtl{mcpCtl: mcpCtl{st: a.s.Store}}, projects: filepath.Join(root, "studio-claude", "projects")}
	proj := filepath.Join(cb.projects, handover.ProjectDir(folderB))
	must(t, os.MkdirAll(filepath.Join(proj, session, "subagents"), 0o700))
	big := bytes.Repeat([]byte(`{"type":"user","message":"fix the failing test"}`+"\n"), 30000) // about 1.4 MB: several parts
	must(t, os.WriteFile(filepath.Join(proj, session+".jsonl"), big, 0o600))
	must(t, os.WriteFile(filepath.Join(proj, session, "subagents", "agent-1.jsonl"), []byte("{}\n"), 0o600))
	// Account files beside the projects folder never travel.
	must(t, os.WriteFile(filepath.Join(filepath.Dir(cb.projects), ".credentials.json"), []byte(`{"token":"not for travel"}`), 0o600))
	b.s.Ctl, a.s.Ctl = cb, ca
	return a, b, ca, cb, folderA
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func adminHere() access.Caller {
	return access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)
}

// moveHere sends studio's management API's handover through a bus that
// checks it as the API does.
func moveHere(t *testing.T, a *deck, c agenthandover.MoveHereCommand) (agentsvc.Moved, error) {
	t.Helper()
	b := bus.New(nil, nil, nil)
	agentsvc.RegisterMoveHere(b, a.s.Moves)
	return bus.Send[agenthandover.MoveHereCommand, agentsvc.Moved](context.Background(), b, c)
}

// An agent moves from attic to studio over the link: its conversation
// lands in studio's Claude account, every file whole, the account's own
// files left behind; studio's folder goes onto the agent's branch and
// commit through git; studio resumes it, and attic takes it off its deck.
// Both audit logs have each step.
func TestHandoverAcrossMachines(t *testing.T) {
	a, b, ca, cb, folderA := handoverPair(t)
	res, err := moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: adminHere()})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "n3w1d0" || res.From != "attic" || res.Left != "" || !strings.Contains(res.Work, "feature at") {
		t.Fatalf("moved: %+v", res)
	}
	stopped, dismissed, _ := cb.seenMoves()
	if len(stopped) != 1 || len(dismissed) != 1 {
		t.Fatalf("attic stopped %v, dismissed %v", stopped, dismissed)
	}
	_, _, arrived := ca.seenMoves()
	if len(arrived) != 1 || arrived[0].Cwd != folderA || arrived[0].SessionID != cb.session || arrived[0].Title != "shop api" {
		t.Fatalf("studio resumed %+v", arrived)
	}
	from := filepath.Join(cb.projects, handover.ProjectDir(cb.cwd))
	to := filepath.Join(ca.projects, handover.ProjectDir(folderA))
	for _, f := range []string{cb.session + ".jsonl", filepath.Join(cb.session, "subagents", "agent-1.jsonl")} {
		want, _ := os.ReadFile(filepath.Join(from, f))
		got, err := os.ReadFile(filepath.Join(to, f))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v, %d bytes of %d", f, err, len(got), len(want))
		}
	}
	if arrived[0].Transcript != filepath.Join(to, cb.session+".jsonl") {
		t.Errorf("transcript %s", arrived[0].Transcript)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(ca.projects), ".credentials.json")); err == nil {
		t.Error("an account file travelled")
	}
	if head, br := git(t, folderA, "rev-parse", "HEAD"), git(t, folderA, "symbolic-ref", "--short", "HEAD"); head != git(t, cb.cwd, "rev-parse", "HEAD") || br != "feature" {
		t.Errorf("studio's folder is on %s %s", br, head)
	}
	logA, _ := os.ReadFile(a.s.Audit.Path)
	logB, _ := os.ReadFile(b.s.Audit.Path)
	for _, step := range []string{"handover/export", "handover/done"} {
		if !strings.Contains(string(logA), "/v1/agents/k3f9a2@a/"+step+" to attic") || !strings.Contains(string(logB), "/v1/agents/k3f9a2/"+step) {
			t.Errorf("audit misses %s:\nstudio:\n%s\nattic:\n%s", step, logA, logB)
		}
	}
	// No line per part of the archive or per ask whether it is packed, on
	// either machine; attic says once how the export ended.
	for name, log := range map[string][]byte{"studio": logA, "attic": logB} {
		if strings.Contains(string(log), "handover/read") || strings.Contains(string(log), `\"again\":true`) {
			t.Errorf("%s logs the reads:\n%s", name, log)
		}
	}
	if !strings.Contains(string(logB), "handover of k3f9a2 ended") || !strings.Contains(string(logB), "handed over: ") ||
		!strings.Contains(string(logB), "archive sent to studio") {
		t.Errorf("attic has no line for the export's end:\n%s", logB)
	}
	// attic's archive went with the move.
	if d := b.s.archives(); d != "" {
		if ents, _ := os.ReadDir(d); len(ents) != 0 {
			t.Errorf("attic kept %v", ents)
		}
	}
	// Done once: the agent is no longer being handed over on attic.
	if _, err := moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: adminHere()}); err == nil {
		t.Error("a second handover of the same agent passed")
	}
}

// Work that isn't pushed stops a handover before anything is touched,
// unless forced; a symbolic link in the conversation refuses it.
func TestHandoverRefusals(t *testing.T) {
	a, _, ca, cb, folderA := handoverPair(t)
	must(t, os.WriteFile(filepath.Join(cb.cwd, "c.txt"), []byte("three\n"), 0o600))
	git(t, cb.cwd, "add", "c.txt")
	git(t, cb.cwd, "commit", "--quiet", "-m", "three, not pushed")
	_, err := moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: adminHere()})
	if err == nil || !strings.Contains(err.Error(), "not pushed") {
		t.Fatalf("unpushed: %v", err)
	}
	if stopped, _, _ := cb.seenMoves(); len(stopped) != 0 {
		t.Fatalf("attic stopped the agent anyway: %v", stopped)
	}
	git(t, cb.cwd, "push", "--quiet")
	secret := filepath.Join(t.TempDir(), "elsewhere.txt")
	must(t, os.WriteFile(secret, []byte("not in the conversation"), 0o600))
	link := filepath.Join(cb.projects, handover.ProjectDir(cb.cwd), cb.session, "out")
	must(t, os.Symlink(secret, link))
	_, err = moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: adminHere()})
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("symlink: %v", err)
	}
	if _, _, arrived := ca.seenMoves(); len(arrived) != 0 {
		t.Fatalf("studio resumed it anyway")
	}
	if _, err := os.Stat(filepath.Join(ca.projects, handover.ProjectDir(folderA))); err == nil {
		t.Error("studio wrote files for a refused handover")
	}
	// Act scope may not hand agents over.
	act := access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local)
	if _, err := moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: act}); err == nil {
		t.Error("act scope handed an agent over")
	}
}

// The plan says the folder, the conversation's size and what would stop
// the move, over the link, and stops nothing on attic.
func TestHandoverPlanAcrossMachines(t *testing.T) {
	a, _, ca, cb, folderA := handoverPair(t)
	res, err := moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Plan: true, Caller: adminHere()})
	if err != nil {
		t.Fatal(err)
	}
	pl := res.Plan
	if pl == nil || pl.From != "attic" || pl.Folder != folderA || pl.Files != 2 || pl.Bytes < 1<<20 || pl.Estimate <= 0 || pl.Estimate > pl.Bytes ||
		pl.Work.Branch != "feature" || len(pl.Refused) != 0 {
		t.Fatalf("plan: %+v", pl)
	}
	must(t, os.WriteFile(filepath.Join(cb.cwd, "c.txt"), []byte("three\n"), 0o600))
	git(t, cb.cwd, "add", "c.txt")
	git(t, cb.cwd, "commit", "--quiet", "-m", "three, not pushed")
	res, err = moveHere(t, a, agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Plan: true, Caller: adminHere()})
	if err != nil || res.Plan == nil || len(res.Plan.Refused) != 1 || !strings.Contains(res.Plan.Refused[0], "not pushed") {
		t.Fatalf("unpushed: %+v %v", res.Plan, err)
	}
	if stopped, _, _ := cb.seenMoves(); len(stopped) != 0 {
		t.Fatalf("a plan stopped the agent: %v", stopped)
	}
	if _, _, arrived := ca.seenMoves(); len(arrived) != 0 {
		t.Fatal("a plan moved it")
	}
}

// A handover is asked on the machine the agent goes to, never sent on;
// and attic takes the calls of a handover only from another machine.
func TestHandoverStaysDirect(t *testing.T) {
	a, b, _, _, folderA := handoverPair(t)
	from := adminHere()
	from.FromMachine = true
	if _, err := a.s.Moves().Here(context.Background(), agenthandover.MoveHereCommand{AgentID: "k3f9a2@a", Folder: folderA, Caller: from}); err == nil {
		t.Error("a handover from another machine went on")
	}
	if _, err := bus.Send[agenthandover.ExportCommand, handover.Manifest](context.Background(), b.s.Commands(),
		agenthandover.ExportCommand{AgentID: "k3f9a2", Caller: adminHere()}); err == nil {
		t.Error("attic exported a conversation to a caller on its own computer")
	}
	if _, err := bus.Send[agenthandover.ReadCommand, agentsvc.Chunk](context.Background(), b.s.Commands(),
		agenthandover.ReadCommand{AgentID: "k3f9a2", Caller: from}); err == nil {
		t.Error("attic read a conversation it isn't handing over")
	}
}

// A restart of attic's agent asked on studio runs on attic over the link,
// with who asked; the answer's words from attic are cleaned; a restart
// another machine sent never goes on.
func TestRestartOnAnotherMachine(t *testing.T) {
	a, b, _, cb, _ := handoverPair(t)
	res, err := bus.Send[agentrestart.AgentRestartCommand, agentsvc.Restarted](context.Background(), a.s.Commands(),
		agentrestart.AgentRestartCommand{AgentID: "k3f9a2@a", Caller: adminHere()})
	if err != nil || res.Result.Result != model.RestartStarted || res.Result.ID != "k3f9a2@a" {
		t.Fatalf("restart: %v %+v", err, res.Result)
	}
	if strings.ContainsAny(res.Result.Title, "\x1b\a") {
		t.Errorf("title not cleaned: %q", res.Result.Title)
	}
	cb.hmu.Lock()
	n := len(cb.restarts)
	cb.hmu.Unlock()
	if n != 1 {
		t.Fatalf("attic restarted %d", n)
	}
	logB, _ := os.ReadFile(b.s.Audit.Path)
	if !strings.Contains(string(logB), "/v1/agents/k3f9a2/restart") {
		t.Errorf("attic's audit:\n%s", logB)
	}
	from := adminHere()
	from.FromMachine = true
	if _, err := bus.Send[agentrestart.AgentRestartCommand, agentsvc.Restarted](context.Background(), a.s.Commands(),
		agentrestart.AgentRestartCommand{AgentID: "k3f9a2@a", Caller: from}); err == nil {
		t.Error("a restart from another machine went on")
	}
	act := access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local)
	if _, err := bus.Send[agentrestart.AgentRestartCommand, agentsvc.Restarted](context.Background(), a.s.Commands(),
		agentrestart.AgentRestartCommand{AgentID: "k3f9a2@a", Caller: act}); err == nil {
		t.Error("act scope restarted an agent")
	}
}
