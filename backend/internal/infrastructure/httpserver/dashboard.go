package httpserver

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/httpapi"
)

// ---- loopback listener: the web UI and the API behind the cookie session ----

// DashboardDeps is what the dashboard needs from the deck, asked on every
// request.
type DashboardDeps struct {
	// Addr is the dashboard's own address (127.0.0.1:<port>); Session the
	// session cookie's value, and Logins the one-time codes that set it.
	Addr    string
	Session string
	Logins  *Logins
	// Static is the web UI's files.
	Static fs.FS
	// Admin serves the management API, /admin/v1 (nil: not served).
	Admin http.Handler
	// MCP serves POST /mcp, which takes a token, not the cookie.
	MCP http.HandlerFunc
	// Audited serves a call as the dashboard (Audit.Audited).
	Audited func(by access.Caller, h http.Handler) http.Handler
}

// Dashboard serves the loopback dashboard: the web UI and the
// cookie-authenticated API behind a host check (DNS-rebinding guard) and a
// same-origin check for writes. localhost visitors are sent to 127.0.0.1,
// where the session cookie belongs, so a bookmark on either name works.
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
			// MCP clients send a token, not the session cookie. A browser page
			// on another site can't use it: its Origin is refused.
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				httpapi.WriteError(w, http.StatusForbidden, "bad origin")
				return
			}
			d.MCP(w, r)
			return
		}
		// The session cookie belongs to 127.0.0.1; send localhost visitors there
		// so a bookmark on either name works.
		if strings.HasPrefix(r.Host, "localhost") && r.Method == http.MethodGet && !isAPI(r.URL.Path) {
			http.Redirect(w, r, "http://"+d.Addr+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/login" {
			if d.Logins.Redeem(r.URL.Query().Get("code")) {
				http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: d.Session, Path: "/",
					HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600})
				http.Redirect(w, r, SafeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
				return
			}
			httpapi.WriteError(w, http.StatusUnauthorized, "login link expired — run `agentctl web` again")
			return
		}
		if !isAPI(r.URL.Path) {
			switch r.URL.Path {
			case "/fixture.json":
				http.NotFound(w, r) // dev-only file never served by the daemon
				return
			case "/", "/settings", "/settings/": // one app: the deck (Home) and its settings
				http.ServeFileFS(w, r, d.Static, "settings.html")
				return
			}
			static.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(SessionCookie)
		if err != nil || !Equal(c.Value, d.Session) {
			httpapi.WriteError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("Origin") != "http://"+r.Host {
			httpapi.WriteError(w, http.StatusForbidden, "bad origin")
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

// isAPI: the paths behind the session cookie (everything else is the
// dashboard's static files).
func isAPI(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/admin/")
}
