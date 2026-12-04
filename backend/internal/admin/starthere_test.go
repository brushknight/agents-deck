package admin

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Start here: offered only for a folder that is here and on the branch the
// other machine's agent was on; it starts there and sends the last prompt.
func TestStartHere(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r := newRig(t)
	work := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "fix-login"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", work}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	q := func(folder, branch string) map[string]any {
		_, out := r.do(t, "GET", "/admin/v1/start-here?folder="+folder+"&branch="+branch, "")
		return out
	}
	r.a.Starter = &fakeStarter{}
	if out := q(work, "fix-login"); out["ok"] != true || out["branch"] != "fix-login" {
		t.Errorf("here, on its branch: %v", out)
	}
	if out := q(work, "main"); out["ok"] != false || !strings.Contains(out["why"].(string), "is on fix-login, not main") {
		t.Errorf("another branch: %v", out)
	}
	if out := q(filepath.Join(work, "nope"), "fix-login"); out["ok"] != false || out["folder"] != false || !strings.Contains(out["why"].(string), "no ") {
		t.Errorf("no such folder: %v", out)
	}
	if out := q(t.TempDir(), "fix-login"); out["ok"] != false || !strings.Contains(out["why"].(string), "isn't a git folder") {
		t.Errorf("not git: %v", out)
	}

	st := &fakeStarter{}
	r.a.Starter = st
	if code, out := r.do(t, "POST", "/admin/v1/start-here", body(map[string]any{"folder": work, "branch": "main", "prompt": "go"})); code != 409 {
		t.Errorf("start on the wrong branch: %d %v", code, out)
	}
	code, out := r.do(t, "POST", "/admin/v1/start-here", body(map[string]any{"folder": work, "branch": "fix-login", "prompt": "fix the login", "title": "auth-flow"}))
	if code != 202 || out["id"] != "a1" || out["prompted"] != true {
		t.Fatalf("start: %d %v", code, out)
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		st.mu.Lock()
		done := st.prompted["a1"] != ""
		st.mu.Unlock()
		if done {
			break
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.created) != 1 || st.created[0].Dir != work || st.created[0].Title != "auth-flow" || st.created[0].Tool != "claude" || st.prompted["a1"] != "fix the login" {
		t.Errorf("started %+v, prompted %v", st.created, st.prompted)
	}
}
