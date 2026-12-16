package admin

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/devices"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// projectCalls are the project routes, one request each, with a project
// harbor in folder dir already on the list.
func projectCalls(dir string) []struct{ method, path, body string } {
	return []struct{ method, path, body string }{
		{"GET", "/admin/v1/projects", ""},
		{"GET", "/admin/v1/projects/harbor/today", ""},
		{"POST", "/admin/v1/projects", body(map[string]any{"name": "quay", "folder": filepath.Join(dir, "quay")})},
		{"POST", "/admin/v1/projects/harbor/update", body(map[string]any{"name": "harbor", "folder": dir, "tool": "codex"})},
		{"POST", "/admin/v1/projects/harbor/start", body(map[string]any{"prompt": "fix the tests"})},
		{"POST", "/admin/v1/projects/quay/remove", ""},
	}
}

// harborRig is a rig with a starter and a project harbor; dir is its
// folder, and quay a folder beside it for a second project.
func harborRig(t *testing.T) (*rig, string, *fakeStarter) {
	t.Helper()
	r := newRig(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "quay"), 0o700); err != nil {
		t.Fatal(err)
	}
	st := &fakeStarter{}
	r.a.Starter = st
	if code, out := r.do(t, "POST", "/admin/v1/projects", body(map[string]any{"name": "harbor", "folder": dir})); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	return r, dir, st
}

// The projects work on this computer only: from a caller on the network,
// whatever its scope, every call is refused before its body is read or
// projects.json written, nothing starts, and the refusal is audited once.
func TestProjectsRefusedFromTheNetwork(t *testing.T) {
	r, dir, st := harborRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	file, _ := os.ReadFile(filepath.Join(r.dir, "projects.json"))
	for _, scope := range []access.Scope{access.Admin, access.Act} {
		netCaller := access.Caller{Kind: access.KindDevice, Name: "desk-panel"}.Holding(scope, access.Network)
		r.a.Caller = func(*http.Request) access.Caller { return netCaller }
		before := len(auditLines(t, audit))
		for _, c := range projectCalls(dir) {
			code, out := r.do(t, c.method, c.path, c.body)
			want := "this works on this computer only"
			if scope == access.Act {
				want = "desk-panel may act, this needs admin"
			}
			if code != http.StatusForbidden || out["error"] != want {
				t.Errorf("%s %s as %s: %d %v", c.method, c.path, scope, code, out)
			}
		}
		lines := auditLines(t, audit)[before:]
		if len(lines) != len(projectCalls(dir)) {
			t.Fatalf("%s: %d lines for %d calls: %+v", scope, len(lines), len(projectCalls(dir)), lines)
		}
		for i, l := range lines {
			c := projectCalls(dir)[i]
			if l.Status != 403 || l.Device != "desk-panel" || l.Action != c.method+" "+c.path {
				t.Errorf("line %d: %+v", i, l)
			}
		}
	}
	if now, _ := os.ReadFile(filepath.Join(r.dir, "projects.json")); string(now) != string(file) {
		t.Errorf("projects.json changed:\n%s", now)
	}
	if len(st.created) != 0 {
		t.Errorf("started: %+v", st.created)
	}
}

// The listener writes the line of each change (server.Audited), so the
// bus writes none; a refused query's line is the bus's. Without a
// listener writing it, the bus writes it: the status the API answered,
// and the project the path names.
func TestProjectsAuditedOnce(t *testing.T) {
	r, dir, _ := harborRig(t)
	audit := filepath.Join(r.dir, "audit.log")
	r.a.Audit = &devices.Audit{Path: audit}
	r.a.Audited = func(context.Context) bool { return true }
	for _, c := range projectCalls(dir) {
		if code, out := r.do(t, c.method, c.path, c.body); code >= 300 {
			t.Fatalf("%s %s: %d %v", c.method, c.path, code, out)
		}
	}
	if code, _ := r.do(t, "POST", "/admin/v1/projects/nope/remove", ""); code != 404 {
		t.Fatalf("remove nope: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 0 {
		t.Fatalf("the bus wrote a line the listener writes: %+v", l)
	}
	r.a.Audited = func(context.Context) bool { return false } // the listener marks no GET
	r.a.Caller = func(*http.Request) access.Caller { return access.Caller{} }
	if code, _ := r.do(t, "GET", "/admin/v1/projects/harbor/today", ""); code != 403 {
		t.Fatalf("today: %d", code)
	}
	if l := auditLines(t, audit); len(l) != 1 || l[0].Status != 403 || l[0].Action != "GET /admin/v1/projects/harbor/today" {
		t.Fatalf("lines: %+v", l)
	}
	r.a.Audited = nil
	r.a.Caller = func(*http.Request) access.Caller { return localAdmin }
	for _, c := range []struct {
		path, body string
		code       int
		action     string
		detail     string
	}{
		{"/admin/v1/projects/nope/remove", "", 404, "POST /admin/v1/projects/nope/remove", "no project called nope"},
		{"/admin/v1/projects", body(map[string]any{"name": "HARBOR", "folder": dir}), 409, "POST /admin/v1/projects", "there is a project called HARBOR already"},
		{"/admin/v1/projects/harbor/update", "{", 400, "POST /admin/v1/projects/harbor/update", "the body is not valid JSON"},
		{"/admin/v1/projects/harbor/start", "", 202, "POST /admin/v1/projects/harbor/start", ""},
	} {
		before := len(auditLines(t, audit))
		if code, out := r.do(t, "POST", c.path, c.body); code != c.code {
			t.Fatalf("%s: %d %v", c.path, code, out)
		}
		l := auditLines(t, audit)[before:]
		want := c.code
		if want == 202 {
			want = 200 // the bus's line for a command that went through
		}
		if len(l) != 1 || l[0].Status != want || l[0].Action != c.action || l[0].Detail != c.detail || l[0].Device != "local" {
			t.Errorf("%s: %+v", c.path, l)
		}
	}
}

// projects.json is written whole, in place of the old one, readable by
// this user only, and leaves nothing beside it. A write that fails is a
// 500 with the reason, and the list stays as it was.
func TestProjectsFileWholeAndPrivate(t *testing.T) {
	r, dir, _ := harborRig(t)
	path := filepath.Join(r.dir, "projects.json")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if code, out := r.do(t, "POST", "/admin/v1/projects", body(map[string]any{"name": "quay", "folder": filepath.Join(dir, "quay")})); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("projects.json: %v %v", fi.Mode(), err)
	}
	if os.SameFile(old, fi) {
		t.Error("projects.json was written in place, not replaced whole")
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), "{\n  \"projects\": [\n") || strings.Count(string(b), `"name"`) != 2 || strings.Contains(string(b), `"path"`) {
		t.Errorf("projects.json:\n%s", b)
	}
	left, _ := filepath.Glob(filepath.Join(r.dir, ".projects.json*"))
	more, _ := filepath.Glob(filepath.Join(r.dir, "projects.json?*"))
	if len(left)+len(more) != 0 {
		t.Errorf("left beside it: %v %v", left, more)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	// The data folder can't be written: the change fails whole.
	if err := os.Chmod(r.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(r.dir, 0o700) })
	code, out := r.do(t, "POST", "/admin/v1/projects/quay/remove", "")
	if msg, _ := out["error"].(string); code != 500 || !strings.Contains(msg, "projects.json") {
		t.Errorf("remove in a read-only folder: %d %v", code, out)
	}
	os.Chmod(r.dir, 0o700)
	if ps := r.a.Projects(); len(ps) != 2 {
		t.Errorf("after a failed write: %+v", ps)
	}
}

// The screens hear of every change to which project an agent is in (an
// add, a rename, a folder, a remove) and of nothing else: not a refused
// change, a read, a start, or a save that changes only the tool.
func TestProjectsTellTheScreens(t *testing.T) {
	r, dir, _ := harborRig(t)
	ch, stop := r.a.Store.Subscribe()
	defer stop()
	drain := func() {
		for {
			select {
			case <-ch:
			case <-time.After(100 * time.Millisecond):
				return
			}
		}
	}
	told := func() bool {
		select {
		case <-ch:
			drain()
			return true
		case <-time.After(300 * time.Millisecond):
			return false
		}
	}
	drain()
	quay := filepath.Join(dir, "quay")
	for _, c := range []struct {
		method, path, body string
		code               int
		tell               bool
	}{
		{"POST", "/admin/v1/projects", body(map[string]any{"name": "quay", "folder": quay}), 200, true},
		{"POST", "/admin/v1/projects", body(map[string]any{"name": "quay", "folder": quay}), 409, false},
		{"GET", "/admin/v1/projects", "", 200, false},
		{"POST", "/admin/v1/projects/quay/update", body(map[string]any{"name": "quay", "folder": quay, "tool": "codex"}), 200, false},
		{"POST", "/admin/v1/projects/quay/update", body(map[string]any{"name": "pier", "folder": quay}), 200, true},
		{"POST", "/admin/v1/projects/pier/start", "", 202, false},
		{"POST", "/admin/v1/projects/pier/remove", "", 204, true},
		{"POST", "/admin/v1/projects/pier/remove", "", 404, false},
	} {
		if code, out := r.do(t, c.method, c.path, c.body); code != c.code {
			t.Fatalf("%s %s: %d %v", c.method, c.path, code, out)
		}
		if got := told(); got != c.tell {
			t.Errorf("%s %s: told %v, want %v", c.method, c.path, got, c.tell)
		}
	}
}
