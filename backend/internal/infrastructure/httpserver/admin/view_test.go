package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node"
)

// fakeViewer stands in for the node manager.
type fakeViewer struct {
	calls []string
	err   error
}

func (f *fakeViewer) OpenView(_ context.Context, machine, password, by string) (node.ViewOpen, error) {
	f.calls = append(f.calls, "open "+machine+" by "+by)
	if f.err != nil {
		return node.ViewOpen{}, f.err
	}
	return node.ViewOpen{Machine: machine, Idle: 900, Expires: time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)}, nil
}

func (f *fakeViewer) ReadView(_ context.Context, machine, what string) ([]byte, error) {
	f.calls = append(f.calls, "read "+machine+" "+what)
	if f.err != nil {
		return nil, f.err
	}
	return []byte(`{"version":"0.9.0"}`), nil
}

func (f *fakeViewer) CloseView(_ context.Context, machine, by string) bool {
	f.calls = append(f.calls, "leave "+machine+" by "+by)
	return true
}

func viewAdminFor(kind access.Kind, v *fakeViewer) http.Handler {
	a := &Admin{Version: "0.9.0", Caller: func(*http.Request) access.Caller {
		return access.Caller{Kind: kind}.Holding(access.Admin, access.Local)
	}}
	if v != nil {
		a.Views = func() Viewer { return v }
	}
	return a.Handler()
}

func viewDo(h http.Handler, method, path, body string) (int, map[string]any) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestViewRoutesAreForTheDashboardOnly(t *testing.T) {
	v := &fakeViewer{}
	// The unix socket and an MCP token get 404, and the viewer is never asked.
	for _, kind := range []access.Kind{access.KindLocal, access.KindToken, access.KindDevice} {
		h := viewAdminFor(kind, v)
		for _, c := range [][3]string{
			{"POST", "/admin/v1/machines/garage/view", `{"password":"correct horse battery"}`},
			{"GET", "/admin/v1/machines/garage/view/settings", ""},
			{"POST", "/admin/v1/machines/garage/view/leave", ""},
		} {
			if code, _ := viewDo(h, c[0], c[1], c[2]); code != http.StatusNotFound {
				t.Errorf("%v %s %s: %d", kind, c[0], c[1], code)
			}
		}
	}
	if len(v.calls) != 0 {
		t.Fatalf("the viewer was asked: %v", v.calls)
	}

	h := viewAdminFor(access.KindWeb, v)
	code, out := viewDo(h, "POST", "/admin/v1/machines/garage/view", `{"password":"correct horse battery"}`)
	if code != http.StatusOK || out["machine"] != "garage" || out["idle"] != float64(900) || out["expires"] != "2026-12-28T11:00:00Z" {
		t.Fatalf("open: %d %v", code, out)
	}
	if code, out := viewDo(h, "GET", "/admin/v1/machines/garage/view/system", ""); code != http.StatusOK || out["version"] != "0.9.0" {
		t.Fatalf("read: %d %v", code, out)
	}
	if code, out := viewDo(h, "POST", "/admin/v1/machines/garage/view/leave", ""); code != http.StatusOK || out["left"] != true {
		t.Fatalf("leave: %d %v", code, out)
	}
	want := "open garage by web|read garage system|leave garage by web"
	if got := strings.Join(v.calls, "|"); got != want {
		t.Errorf("calls: %s", got)
	}
	// No password, no call.
	if code, _ := viewDo(h, "POST", "/admin/v1/machines/garage/view", `{}`); code != http.StatusBadRequest || len(v.calls) != 3 {
		t.Errorf("an open without a password: %d %v", code, v.calls)
	}
	// A machine in no workspace.
	if code, _ := viewDo(viewAdminFor(access.KindWeb, nil), "GET", "/admin/v1/machines/garage/view/system", ""); code != http.StatusNotImplemented {
		t.Errorf("without a workspace: %d", code)
	}
}

// Each way a view call fails has its own status, and none is 401: that one
// would send the dashboard to its own login.
func TestViewRefusalsForTheDashboard(t *testing.T) {
	until := time.Date(2026, 12, 28, 10, 15, 0, 0, time.UTC)
	for _, c := range []struct {
		err  *node.ViewError
		code int
		key  string
		val  any
	}{
		{&node.ViewError{Reason: node.ViewWrong, Message: "wrong password", Left: 3}, http.StatusForbidden, "left", float64(3)},
		{&node.ViewError{Reason: node.ViewLocked, Message: "locked", RetryAfter: 900, Until: until}, http.StatusTooManyRequests, "retryAfter", float64(900)},
		{&node.ViewError{Reason: node.ViewLocked, Message: "locked", RetryAfter: 900, Until: until}, http.StatusTooManyRequests, "until", "2026-12-28T10:15:00Z"},
		{&node.ViewError{Reason: node.ViewOff, Message: "viewing is off on garage"}, http.StatusConflict, "reason", "off"},
		{&node.ViewError{Reason: node.ViewOld, Message: "old"}, http.StatusConflict, "reason", "old"},
		{&node.ViewError{Reason: node.ViewAway, Message: "garage is away"}, http.StatusServiceUnavailable, "error", "garage is away"},
		{&node.ViewError{Reason: node.ViewEnded, Message: "ended", Why: "idle"}, http.StatusGone, "why", "idle"},
		{&node.ViewError{Reason: node.ViewNoRead, Message: "a view can't read that"}, http.StatusBadRequest, "reason", "noread"},
		{&node.ViewError{Reason: node.ViewRefused, Message: "garage: no"}, http.StatusBadGateway, "reason", "refused"},
	} {
		h := viewAdminFor(access.KindWeb, &fakeViewer{err: c.err})
		for _, call := range [][3]string{{"POST", "/admin/v1/machines/garage/view", `{"password":"x"}`}, {"GET", "/admin/v1/machines/garage/view/state", ""}} {
			code, out := viewDo(h, call[0], call[1], call[2])
			if code != c.code || out[c.key] != c.val || code == http.StatusUnauthorized {
				t.Errorf("%s %s: %d %v, want %d with %s=%v", c.err.Reason, call[0], code, out, c.code, c.key, c.val)
			}
		}
	}
}
