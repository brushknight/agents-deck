package server

import (
	"net/http"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
)

// The management API asks its queries as Checked: on the unix socket that is
// this computer, on the loopback dashboard the web, both with admin and on
// the local surface. A request no listener took has no scope.
func TestCheckedForTheManagementAPI(t *testing.T) {
	s, _ := newTestServer()
	var got []access.Caller
	s.Admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, Checked(r)) })
	do(s.UnixHandler(nil), "GET", "/admin/v1/diagnostics", "", nil)
	do(s.LocalHandler(), "GET", "/admin/v1/diagnostics", "", map[string]string{"Cookie": httpserver.SessionCookie + "=websession"})
	want := []access.Caller{httpserver.LocalCaller, httpserver.WebCaller}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("%+v", got)
	}
	for _, c := range got {
		if c.Scope != access.Admin || c.Via != access.Local {
			t.Errorf("%+v", c)
		}
	}
	r, _ := http.NewRequest("GET", "/admin/v1/diagnostics", nil)
	if c := Checked(r); c.Scope != "" || c.Via == access.Local {
		t.Errorf("no listener: %+v", c)
	}
}

// The listeners write the audit line of every call to the management API
// that changes something, and say so (Audited), so its bus writes none: one
// line per command. A GET gets no line from them.
func TestAuditedForTheManagementAPI(t *testing.T) {
	s, _ := newTestServer()
	var got []bool
	s.Admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, Audited(r.Context())) })
	do(s.UnixHandler(nil), "POST", "/admin/v1/jobs/j1/cancel", "", nil)
	do(s.LocalHandler(), "DELETE", "/admin/v1/firmware/builds/t4s3/all", "", map[string]string{"Cookie": httpserver.SessionCookie + "=websession", "Origin": "http://127.0.0.1:7340"})
	do(s.UnixHandler(nil), "GET", "/admin/v1/jobs", "", nil)
	if len(got) != 3 || !got[0] || !got[1] || got[2] {
		t.Fatalf("%v", got)
	}
	r, _ := http.NewRequest("POST", "/admin/v1/jobs/j1/cancel", nil)
	if Audited(r.Context()) {
		t.Error("no listener took it, and it says audited")
	}
}
