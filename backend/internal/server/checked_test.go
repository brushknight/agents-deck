package server

import (
	"net/http"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// The management API asks its queries as Checked: on the unix socket that is
// this computer, on the loopback dashboard the web, both with admin and on
// the local surface. A request no listener took has no scope.
func TestCheckedForTheManagementAPI(t *testing.T) {
	s, _ := newTestServer()
	var got []access.Caller
	s.Admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = append(got, Checked(r)) })
	do(s.UnixHandler(nil), "GET", "/admin/v1/diagnostics", "", nil)
	do(s.LocalHandler(), "GET", "/admin/v1/diagnostics", "", map[string]string{"Cookie": sessionCookie + "=websession"})
	want := []access.Caller{localCaller, webCaller}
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
