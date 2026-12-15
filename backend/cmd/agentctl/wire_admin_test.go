package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The management API the service builds asks its queries as the caller its
// listener checked, and audits refusals in the deck's audit log: through
// the unix socket the diagnostics answer; without a listener they are
// refused.
func TestAdminAsksAsTheListenersCaller(t *testing.T) {
	w := wireDeck(t, true)
	if w.adm.Caller == nil || w.adm.Audit != w.srv.Audit {
		t.Fatalf("caller set: %v, audit is the server's: %v", w.adm.Caller != nil, w.adm.Audit == w.srv.Audit)
	}
	w.srv.Admin = w.adm.Handler()
	rec := httptest.NewRecorder()
	w.srv.UnixHandler(nil).ServeHTTP(rec, httptest.NewRequest("GET", "/admin/v1/diagnostics", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("on the unix socket: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	w.adm.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/admin/v1/diagnostics", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("without a listener: %d", rec.Code)
	}
}
