package server

// An agent's results read from another machine: studio asks, attic reads
// its own agent's folder (a temp git repository) and answers over the real
// TLS link (actPair).

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	resultsport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/results"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/results"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/resultsfs"
)

// agentRepo is a git repository with one commit and the agent's folder
// shop/ in it, changed since: app.go edited, report.html new, a .env, a
// link out of the folder, and a file whose name has an escape in it.
func agentRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	top := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", top, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	dir := filepath.Join(top, "shop")
	put := func(p, s string) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "fix-login")
	put(filepath.Join(dir, "app.go"), "package shop\n")
	put(filepath.Join(top, "notes.txt"), "outside\n")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	put(filepath.Join(dir, "app.go"), "package shop\n\nfunc Login() {}\n")
	put(filepath.Join(dir, "report.html"), "<p>done</p>")
	put(filepath.Join(dir, ".env"), "TOKEN=1")
	put(filepath.Join(dir, "odd\x1b[31m.txt"), "x")
	_ = os.Symlink(filepath.Join(top, "notes.txt"), filepath.Join(dir, "notes.txt"))
	return dir
}

// resultsPair is actPair with attic's agent working in a repository and
// attic reading folders; it waits until studio sees attic's agent.
func resultsPair(t *testing.T) (a, b *deck, ra, rb *relay) {
	t.Helper()
	a, b, ra, rb, _ = actPair(t)
	dir := agentRepo(t)
	b.s.ResultsFolder = resultsfs.Reader{}
	b.s.Store.Remove("k3f9a2")
	b.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "k3f9a2", Title: "shop api", Tool: "claude", Status: model.Idle, Cwd: dir,
		LastAnswer: "Fixed the login. Report at the link.", Results: []string{"https://example.com/report/1"}}})
	waitFor(t, "studio sees attic's agent", 3*time.Second, func() bool {
		for _, x := range a.s.DeckModel().Snapshot().Agents {
			if x.ID == "k3f9a2@a" && x.Cwd == dir {
				return true
			}
		}
		return false
	})
	return
}

func TestResultsFromAnotherMachine(t *testing.T) {
	a, b, _, _ := resultsPair(t)
	h := a.s.UnixHandler(nil)

	var s results.Summary
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result", &s); code != 200 {
		t.Fatalf("summary: %d", code)
	}
	if s.Agent != "k3f9a2@a" || s.Machine != "attic" || !s.Git || s.Branch != "fix-login" || s.Head == "" ||
		s.Answer != "Fixed the login. Report at the link." || len(s.Links) != 1 || s.Links[0] != "https://example.com/report/1" {
		t.Fatalf("summary: %+v", s)
	}
	got := map[string]string{}
	for _, c := range s.Changed {
		if strings.ContainsAny(c.Path, "\x1b\x07") {
			t.Errorf("a control character reached studio: %q", c.Path)
		}
		got[c.Path] = c.Status
	}
	if got["app.go"] != "modified" || got["report.html"] != "untracked" || got["odd[31m.txt"] != "untracked" {
		t.Errorf("changed: %v", got)
	}

	var d results.Diff
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result/diff", &d); code != 200 || !strings.Contains(d.Text, "+func Login() {}") || strings.Contains(d.Text, "notes.txt") {
		t.Fatalf("diff: %d %+v", code, d)
	}

	var f results.File
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result/file?path=report.html", &f); code != 200 || string(f.Data) != "<p>done</p>" || f.Path != "report.html" {
		t.Fatalf("file: %d %+v", code, f)
	}
	for path, want := range map[string]int{
		".env": 400, "../notes.txt": 400, "%2Fetc%2Fhosts": 400, "notes.txt": 404, "missing.txt": 404, "": 400, ".git/config": 400,
	} {
		if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result/file?path="+path, nil); code != want {
			t.Errorf("file %q: %d, want %d", path, code, want)
		}
	}

	// Attic's log says who asked, and what was read.
	var asked, diffLine, fileLine bool
	for _, l := range auditLines(t, b.s) {
		asked = asked || (l.Device == "studio" && strings.Contains(l.Detail, "asked by local@studio"))
		diffLine = diffLine || (l.Action == "GET /v1/agents/k3f9a2/result/diff" && l.Device == "studio" && l.Status == 200)
		fileLine = fileLine || (l.Action == "GET /v1/agents/k3f9a2/result/file" && strings.HasPrefix(l.Detail, "report.html, 11 bytes"))
	}
	if !asked || !diffLine || !fileLine {
		t.Errorf("attic's audit: asked %v diff %v file %v: %+v", asked, diffLine, fileLine, auditLines(t, b.s))
	}

	// MCP reads it too.
	planner := devices.Device{Name: "mcp:planner", Kind: devices.Network, Scope: access.Act, As: access.Token("planner", "")}
	out, err := mcpOf(a.s).CallTool(planner, "get_result", mcpArgs{"agent_id": "k3f9a2@a", "path": "report.html"})
	if err != nil || !strings.Contains(out, `"size":11,"text"`) {
		t.Fatalf("mcp get_result: %v %s", err, out)
	}
}

// Who asked holds no more on attic than their scope on studio, nor more
// than attic lets studio do: view reads the summary, never the diff or a
// file.
func TestResultsHoldTheLowerScope(t *testing.T) {
	a, b, _, _ := resultsPair(t)
	viewer := devices.Device{Name: "mcp:viewer", Kind: devices.Network, Scope: access.View, As: access.Token("viewer", "")}
	if _, err := mcpOf(a.s).CallTool(viewer, "get_result", mcpArgs{"agent_id": "k3f9a2@a"}); err != nil {
		t.Fatalf("view reads the summary: %v", err)
	}
	for _, args := range []mcpArgs{{"agent_id": "k3f9a2@a", "diff": true}, {"agent_id": "k3f9a2@a", "path": "report.html"}} {
		if out, err := mcpOf(a.s).CallTool(viewer, "get_result", args); err == nil || !strings.Contains(err.Error(), "needs act") {
			t.Errorf("view caller %v: %v %s", args, err, out)
		}
	}
	// Studio itself may only view on attic: even local (admin) gets no diff.
	if err := b.s.Devices.SetScope("studio", access.View); err != nil {
		t.Fatal(err)
	}
	h := a.s.UnixHandler(nil)
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result", nil); code != 200 {
		t.Errorf("summary with studio at view: %d", code)
	}
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result/diff", nil); code != http.StatusForbidden {
		t.Errorf("diff with studio at view: %d", code)
	}
	if code := getJSON(t, h, "/v1/agents/k3f9a2@a/result/file?path=report.html", nil); code != http.StatusForbidden {
		t.Errorf("file with studio at view: %d", code)
	}
}

// A read from another machine is for the receiver's own agents only: attic
// never reads studio's agent for it (no relay to a third machine), and a
// scope that isn't one, or an unknown read, does nothing.
func TestResultsNeverGoOn(t *testing.T) {
	a, b, _, _ := resultsPair(t)
	a.s.ResultsFolder = resultsfs.Reader{}
	a.s.Store.Add(&sessions.Entry{A: model.Agent{ID: "m7q2xd", Title: "docs", Tool: "claude", Status: model.Idle, Cwd: t.TempDir()}})
	waitFor(t, "attic sees studio's agent", 3*time.Second, func() bool {
		for _, x := range b.s.DeckModel().Snapshot().Agents {
			if x.ID == "m7q2xd@s" {
				return true
			}
		}
		return false
	})
	for _, r := range []struct {
		req  resultsport.Request
		code int
	}{
		{resultsport.Request{By: "local@studio", Scope: "admin", Agent: "m7q2xd@s", What: resultsport.WhatSummary}, 400},
		{resultsport.Request{By: "local@studio", Scope: "root", Agent: "k3f9a2", What: resultsport.WhatSummary}, 400},
		{resultsport.Request{By: "local@studio", Scope: "admin", Agent: "k3f9a2", What: "everything"}, 400},
		{resultsport.Request{By: "local@studio", Scope: "admin", Agent: "zzzzzz", What: resultsport.WhatDiff}, 404},
	} {
		_, err := a.s.Node.Read(context.Background(), "attic", r.req)
		if statusOf(err) != r.code {
			t.Errorf("%+v: %v (%d), want %d", r.req, err, statusOf(err), r.code)
		}
	}
}

// A machine out of reach: a read waits for nobody.
func TestResultsWhileApart(t *testing.T) {
	a, _, ra, rb := resultsPair(t)
	ra.down()
	rb.down()
	waitFor(t, "attic out of reach", node.AwayAfter+time.Second, func() bool { return !reachable(a, "attic") })
	w := map[string]string{}
	if code := getJSON(t, a.s.UnixHandler(nil), "/v1/agents/k3f9a2@a/result", &w); code != http.StatusServiceUnavailable {
		t.Fatalf("summary while apart: %d", code)
	}
}

func statusOf(err error) int {
	var r *apperrors.Refusal
	if errors.As(err, &r) {
		return r.Status
	}
	return 0
}
