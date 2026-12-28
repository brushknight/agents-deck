package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

// A view's read of the management API is what the page's GET answers, for
// the caller the listener uses: this machine's dashboard, marked as asked
// from another machine.
func TestViewReadIsThePagesAnswer(t *testing.T) {
	r := newRig(t)
	by := access.Caller{Kind: access.KindWeb}.Holding(access.Admin, access.Local)
	by.FromMachine = true
	r.a.Caller = func(*http.Request) access.Caller { return by }
	for _, what := range ViewReads {
		if what == "mcp" {
			continue // the rig keeps no tokens: both ways answer that there are none
		}
		v, err := r.a.ViewRead(context.Background(), what, by)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		got, _ := json.Marshal(v)
		w := httptest.NewRecorder()
		r.h.ServeHTTP(w, httptest.NewRequest("GET", "/admin/v1/"+what, nil))
		var a, b any
		_ = json.Unmarshal(got, &a)
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		if w.Code != http.StatusOK || !reflect.DeepEqual(a, b) {
			t.Errorf("%s: the read and GET /admin/v1/%s differ (%d)\n read %s\n page %s", what, what, w.Code, got, w.Body.String())
		}
	}
	// A caller without admin scope is refused by the queries themselves.
	low := access.Caller{Kind: access.KindWeb}.Holding(access.View, access.Local)
	for _, what := range []string{"system", "settings", "devices", "ports", "projects", "update"} {
		if _, err := r.a.ViewRead(context.Background(), what, low); err == nil {
			t.Errorf("%s answers a caller with view scope", what)
		}
	}
	// Nothing else is a read.
	for _, what := range []string{"", "diagnostics", "events", "jobs", "telegram", "bluetooth", "state", "../system"} {
		if v, err := r.a.ViewRead(context.Background(), what, by); err == nil {
			t.Errorf("%q is read: %v", what, v)
		}
	}
}

// ViewReads and the deck's own reads are together the reads of a view.
func TestViewReadsAreInTheList(t *testing.T) {
	all := append([]string{"state", "map", "accounts", "machines"}, ViewReads...)
	sort.Strings(all)
	if !reflect.DeepEqual(all, viewpass.Reads()) {
		t.Errorf("have %v, a view reads %v", all, viewpass.Reads())
	}
}
