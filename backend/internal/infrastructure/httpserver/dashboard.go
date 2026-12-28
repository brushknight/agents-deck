package httpserver

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// ---- loopback listener: the web UI and the API behind the dashboard's session ----

// DashboardDeps is what the dashboard needs from the deck, asked on every
// request.
type DashboardDeps struct {
	// Addr is the dashboard's own address (127.0.0.1:<port>); Sessions its
	// sessions, and Logins the one-time codes that start one.
	Addr     string
	Sessions *Sessions
	Logins   *Logins
	// Static is the web UI's files.
	Static fs.FS
	// Admin serves the management API, /admin/v1 (nil: not served).
	Admin http.Handler
	// MCP serves POST /mcp, which takes a token, not the cookie.
	MCP http.HandlerFunc
	// Audited serves a call as the dashboard (Audit.Audited).
	Audited func(by access.Caller, h http.Handler) http.Handler
}

// Dashboard serves the loopback dashboard: the web UI and the API behind a
// host check (DNS-rebinding guard), a session (its cookie and its page
// key, session.go) and a same-origin check for writes. localhost visitors
// are sent to 127.0.0.1, where the session belongs, so a bookmark on
// either name works.
func Dashboard(routes http.Handler, deps func() DashboardDeps) http.Handler {
	d0 := deps()
	alt := strings.Replace(d0.Addr, "127.0.0.1", "localhost", 1)
	static := http.FileServerFS(d0.Static)
	return secureHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := deps()
		if r.Host != d.Addr && r.Host != alt {
			httpapi.WriteError(w, http.StatusMisdirectedRequest, "bad host")
			return
		}
		if r.URL.Path == "/mcp" {
			// MCP clients send a token, not the session. A browser page on
			// another site can't use it: its Origin is refused.
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				httpapi.WriteError(w, http.StatusForbidden, "bad origin")
				return
			}
			d.MCP(w, r)
			return
		}
		// The session belongs to 127.0.0.1; send localhost visitors there
		// so a bookmark on either name works.
		if strings.HasPrefix(r.Host, "localhost") && r.Method == http.MethodGet && !isAPI(r.URL.Path) {
			http.Redirect(w, r, "http://"+d.Addr+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/session" || strings.HasPrefix(r.URL.Path, "/session/") {
			serveSession(w, r, d)
			return
		}
		if !isAPI(r.URL.Path) {
			switch r.URL.Path {
			case "/fixture.json":
				http.NotFound(w, r) // dev-only file never served by the daemon
				return
			case "/", "/settings", "/settings/", "/login":
				// One app: the deck (Home) and its settings. Opened by a login
				// link (/login?code=&next=) it first trades the link's code for
				// a session (POST /session), then goes on to next. The link's
				// answer sets nothing itself.
				http.ServeFileFS(w, r, d.Static, "settings.html")
				return
			}
			static.ServeHTTP(w, r)
			return
		}
		if !sameOrigin(r) {
			httpapi.WriteError(w, http.StatusForbidden, "bad origin")
			return
		}
		if _, ok := inSession(w, r, d, true); !ok {
			httpapi.WriteError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/admin/") {
			if d.Admin == nil {
				httpapi.WriteError(w, http.StatusNotFound, "this service has no management API")
				return
			}
			d.Audited(WebCaller, d.Admin).ServeHTTP(w, r)
			return
		}
		d.Audited(WebCaller, routes).ServeHTTP(w, r)
	}))
}

// sameOrigin: a request that changes something comes from the dashboard's
// own pages. A read may come without an Origin (the browser sends none for
// a same-origin GET), but never with another one.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return o == "" || o == "http://"+r.Host
	}
	return o == "http://"+r.Host
}

// inSession says whether the request carries both halves of a live
// session: the cookie, and the page key in the X-Deck-Key header. It gives
// the cookie value of that session.
//
// Any cookie of the session's name counts, not only the first. Another
// port of 127.0.0.1 can set a cookie of this name with a longer Path
// ("agentsterm_session_7340=x; Path=/v1"), which the browser then sends
// before the real one, and which a new login (Path=/) doesn't replace:
// reading only the first would lock the dashboard out for good. A cookie
// that opens no session is passed over; it never opens anything.
//
// With ticket, the GET of an event stream (isStream) may carry a one-time
// ticket in its query in place of the key: the browser opens an
// EventSource without the page's headers. The ticket is taken off the
// request before anything else reads it. The cookie is sent again when it
// is due, so it lasts as long as the session.
func inSession(w http.ResponseWriter, r *http.Request, d DashboardDeps, ticket bool) (value string, ok bool) {
	if d.Sessions == nil {
		return "", false
	}
	cookies := r.CookiesNamed(SessionCookie(d.Addr))
	if len(cookies) == 0 {
		return "", false
	}
	check := func(string) (bool, bool) { return false, false }
	if key := r.Header.Get(KeyHeader); key != "" {
		check = func(v string) (bool, bool) { return d.Sessions.Check(v, key) }
	} else if ticket && r.Method == http.MethodGet && isStream(r.URL.Path) {
		q := r.URL.Query()
		if t := q.Get("ticket"); t != "" {
			check = func(v string) (bool, bool) { return d.Sessions.CheckTicket(v, t) }
			q.Del("ticket")
			r.URL.RawQuery = q.Encode()
		}
	}
	for _, c := range cookies {
		if c.Value == "" {
			continue
		}
		if ok, renew := check(c.Value); ok {
			if renew {
				setSessionCookie(w, d.Addr, c.Value, int(SessionIdle/time.Second))
			}
			return c.Value, true
		}
	}
	return "", false
}

// isStream: the two event streams, the only requests a ticket opens.
func isStream(path string) bool { return path == "/v1/events" || path == "/admin/v1/events" }

// setSessionCookie sends the session cookie: for this host only (no
// Domain), never to a script (HttpOnly), never with a request another site
// started (SameSite=Strict). maxAge under 0 takes it away.
func setSessionCookie(w http.ResponseWriter, addr, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie(addr), Value: value, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

// serveSession is the session's own routes, on the dashboard only:
//
//	POST /session          {"code", "next"}: a login. The one-time code from
//	                       the login link starts a session: the cookie in the
//	                       answer's headers, the page key in its body. The
//	                       session the browser had before ends.
//	POST /session/ticket   a one-time ticket for an event stream
//	POST /session/logout   ends this session
//	POST /session/end-all  ends every session, this one too
//
// Each is a POST from the dashboard's own origin; all but the login need
// the session.
func serveSession(w http.ResponseWriter, r *http.Request, d DashboardDeps) {
	if r.Method != http.MethodPost {
		httpapi.WriteError(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if !sameOrigin(r) {
		httpapi.WriteError(w, http.StatusForbidden, "bad origin")
		return
	}
	if d.Sessions == nil {
		httpapi.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// done runs what a route does once the request is let in, with a line
	// in the audit log. A request that is refused gets none: a program on
	// this computer can't fill the log with wrong codes.
	done := func(act http.HandlerFunc) { d.Audited(WebCaller, act).ServeHTTP(w, r) }
	if r.URL.Path == "/session" {
		var body struct{ Code, Next string }
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body)
		next := SafeNext(body.Next)
		if d.Logins == nil || !d.Logins.Redeem(body.Code) {
			httpapi.WriteJSON(w, http.StatusUnauthorized, map[string]string{
				"error": "login link expired: run `agentctl web` again", "next": next})
			return
		}
		done(func(w http.ResponseWriter, r *http.Request) {
			value, key, err := d.Sessions.Start()
			if err != nil {
				httpapi.WriteError(w, http.StatusInternalServerError, "the session can't be kept: "+err.Error())
				return
			}
			// The session this browser had until now ends: the new one
			// takes its place, so a browser holds one session, with a new
			// value at every login.
			for _, c := range r.CookiesNamed(SessionCookie(d.Addr)) {
				d.Sessions.End(c.Value)
			}
			setSessionCookie(w, d.Addr, value, int(SessionIdle/time.Second))
			httpapi.WriteJSON(w, http.StatusOK, map[string]string{"key": key, "next": next})
		})
		return
	}
	value, ok := inSession(w, r, d, false) // the cookie of this session, whatever else came with it
	if !ok {
		httpapi.WriteError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	switch r.URL.Path {
	case "/session/ticket":
		httpapi.WriteJSON(w, http.StatusOK, map[string]string{"ticket": d.Sessions.Ticket(value)})
	case "/session/logout":
		done(func(w http.ResponseWriter, r *http.Request) {
			d.Sessions.End(value)
			setSessionCookie(w, d.Addr, "", -1)
			w.WriteHeader(http.StatusNoContent)
		})
	case "/session/end-all":
		done(func(w http.ResponseWriter, r *http.Request) {
			n, err := d.Sessions.EndAll()
			if err != nil {
				httpapi.WriteError(w, http.StatusInternalServerError, err.Error())
				return
			}
			setSessionCookie(w, d.Addr, "", -1)
			httpapi.WriteJSON(w, http.StatusOK, map[string]int{"ended": n})
		})
	default:
		http.NotFound(w, r)
	}
}

// isAPI: the paths behind the session cookie (everything else is the
// dashboard's static files).
func isAPI(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/admin/")
}
