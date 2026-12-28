package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// A server on another 127.0.0.1 port can set a cookie of the dashboard's
// name for 127.0.0.1 with a longer Path, such as
// "agentsterm_session_7340=x; Path=/v1; Max-Age=31536000". Cookies aren't
// kept apart by port, and the browser sends the longer path first. A login
// sets Path=/, which doesn't replace it. So any cookie of that name that
// opens a session counts, wherever it stands; one that opens none is passed
// over and opens nothing.
func TestACookieSetByAnotherPortLocksNobodyOut(t *testing.T) {
	const addr = "127.0.0.1:7340"
	const real, key = "real-cookie-value-0123456789abcdef", "real-page-key-0123456789abcdef0"
	s := SessionsWith(real, key)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := Dashboard(ok, func() DashboardDeps {
		return DashboardDeps{Addr: addr, Sessions: s, Logins: &Logins{}, Static: fstest.MapFS{},
			Audited: func(_ access.Caller, h http.Handler) http.Handler { return h }}
	})
	call := func(key string, cookies ...string) int {
		r := httptest.NewRequest(http.MethodGet, "http://"+addr+"/v1/state", nil)
		r.Host = addr
		for _, v := range cookies {
			r.AddCookie(&http.Cookie{Name: SessionCookie(addr), Value: v})
		}
		r.Header.Set(KeyHeader, key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := call(key, real); c != 200 {
		t.Fatalf("setup: the real session gets %d", c)
	}
	if c := call(key, "tossed", real); c != 200 {
		t.Fatalf("a cookie set by another port, sent first, locks the real session out: %d", c)
	}
	many := make([]string, 300)
	for i := range many {
		many[i] = "tossed"
	}
	if c := call(key, append(many, real)...); c != 200 {
		t.Errorf("300 of them, sent first: %d", c)
	}
	if c := call(key, real, "tossed"); c != 200 {
		t.Errorf("sent after: %d", c)
	}
	if c := call(key, "", real); c != 200 {
		t.Errorf("an empty one first: %d", c)
	}
	// They open nothing themselves, with or without the real one's key.
	for name, c := range map[string]int{
		"tossed cookies alone":            call(key, "tossed", "tossed"),
		"the real cookie, a wrong key":    call("guess", "tossed", real),
		"the real cookie, no key":         call("", "tossed", real),
		"the key as a cookie":             call(key, key),
		"no cookie at all, the right key": call(key),
	} {
		if c != 401 {
			t.Errorf("%s: %d", name, c)
		}
	}
}
