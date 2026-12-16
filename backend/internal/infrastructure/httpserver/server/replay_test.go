package server

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/devices"
)

// asDevice runs one API call as device d, the way the deck ran a call for
// a device that isn't on the network listener before every transport
// went on the bus (Server.Dispatch, deleted in 0.8.0): the scope read from
// the path, the listener's audit line, the API's routes, and a wait for a
// held agent of at most dispatchWait. Tests use it to act as a device the
// test registry has no certificate for, and as the reference the bus
// transports are compared with (TestBoardCallAnswersAsDispatch,
// TestTelegramPromptAsBefore). The deck itself never replays a call
// through the API (TestTheAPIIsNeverReplayed).
func asDevice(s *Server, d devices.Device, method, path string, body []byte) (int, []byte) {
	u, err := url.ParseRequestURI(path)
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": "bad path"})
		return http.StatusBadRequest, b
	}
	if need := NeedScope(method, u.Path); !d.Scope.Allows(need) {
		s.AuditRefused(d, method, u.Path, need)
		b, _ := json.Marshal(map[string]string{"error": d.Name + " may " + string(d.Scope) + ", this needs " + string(need)})
		return http.StatusForbidden, b
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(bus.WithLockWait(r.Context(), dispatchWait))
	w := httptest.NewRecorder()
	s.audited(deviceCaller(d), s.api()).ServeHTTP(w, r)
	if s.Devices != nil {
		s.Devices.Seen(d.Name)
	}
	return w.Code, w.Body.Bytes()
}

// What the guard below reads, and what it can't see.
//
// The API's routes are the whole API: whoever holds them can run any call.
// So a replay is any of these in the deck's own (non-test) code:
//   - an import of net/http/httptest, under any name;
//   - a type of its own with a WriteHeader method (a writer to catch an
//     answer in), but for the listeners' wrappers in allowedWriters;
//   - a reference, called or not, to what holds the routes: api,
//     apiRoutes, runMux, the HTTP adapter's Routes, or a listener's
//     handler (DeviceHandler, LocalHandler, UnixHandler, webHandler; built
//     in internal/app/listeners),
//     outside the places in routeHolders that build or serve them;
//   - a function called Dispatch or sharedAPI, or a Server.Dispatch method.
//
// It reads names, not types: it can't see a replay inside a place it
// allows (a listener's handler that runs a second call through its own
// routes), a handler reached some way that names none of the above, or an
// answer caught by one of the allowed wrappers.

// replayLeft is each place in the deck's own code that still runs a call
// by replaying it through the API's routes, and why. None is left: a call
// another machine sends went onto the bus last (runFromMachine). A row
// added here must name a place that replays, or the test fails.
var replayLeft = map[string]string{}

// routeHolders are the places that may name what holds the API's routes:
// the API and the listeners build and serve them (the composition root's
// listeners package), and the app hands the listeners to their sockets.
// Each with the names it may use.
var routeHolders = map[string][]string{
	"internal/app/listeners.api":                {"apiRoutes"},
	"internal/app/listeners.apiRoutes":          {"Routes"},
	"internal/infrastructure/httpserver.Routes": {"Routes"},
	"internal/app/listeners.DeviceHandler":      {"api"},
	"internal/app/listeners.LocalHandler":       {"api"},
	"internal/app/listeners.UnixHandler":        {"api"},
	"internal/app.listen":                       {"LocalHandler", "DeviceHandler"},
	"internal/app.unixHandler":                  {"UnixHandler"},
}

// routeNames hold the API's routes.
var routeNames = map[string]bool{
	"api": true, "apiRoutes": true, "runMux": true, "Routes": true,
	"DeviceHandler": true, "LocalHandler": true, "UnixHandler": true, "webHandler": true,
}

// allowedWriters are the deck's own types with a WriteHeader method: each
// wraps a listener's real writer to read the status it answered.
var allowedWriters = map[string]string{
	"internal/infrastructure/httpserver.statusWriter": "the listeners' audit reads the status (Audit.Audited)",
	"internal/infrastructure/decklink.statusWriter":   "a board's firmware download reads the status",
}

// testHelpers are packages of helpers for tests that may import httptest:
// no deck code imports them.
var testHelpers = map[string]bool{"internal/infrastructure/update/updatetest": true}

// replays reads one non-test file of package dir (its path under backend,
// "internal/infrastructure/httpserver/server") and gives each replay it finds, and each place in
// replayLeft it saw replay.
func replays(fset *token.FileSet, dir string, f *ast.File) (found, left []string) {
	where := func(n ast.Node) string { return fset.Position(n.Pos()).String() }
	// The name the file gives httptest, if it imports it.
	ht := ""
	for _, im := range f.Imports {
		if p, _ := strconv.Unquote(im.Path.Value); p == "net/http/httptest" {
			ht = "httptest"
			if im.Name != nil {
				ht = im.Name.Name
			}
		}
	}
	htLeft := ht != "" // every use of httptest is in a place replayLeft names
	for _, d := range f.Decls {
		owner := dir + "." // package level
		switch d := d.(type) {
		case *ast.FuncDecl:
			owner += d.Name.Name
			if d.Name.Name == "Dispatch" || d.Name.Name == "sharedAPI" {
				found = append(found, where(d)+": a func called "+d.Name.Name+" is back")
			}
			if d.Recv != nil && d.Name.Name == "WriteHeader" && len(d.Recv.List) == 1 {
				if t := recvType(d.Recv.List[0].Type); allowedWriters[dir+"."+t] == "" {
					found = append(found, where(d)+": "+t+" is a writer of its own (WriteHeader): it can catch an answer replayed through the API")
				}
			}
		case *ast.GenDecl:
			owner += "var"
		}
		isLeft := replayLeft[owner] != ""
		replayed := false
		ast.Inspect(d, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if ht != "" && x.Name == ht {
					if isLeft {
						replayed = true
					} else {
						htLeft = false
					}
				}
			case *ast.SelectorExpr:
				name := x.Sel.Name
				if !routeNames[name] {
					return true
				}
				if isLeft {
					replayed = true
					return true
				}
				if !slicesContains(routeHolders[owner], name) {
					found = append(found, where(x)+": "+owner+" names "+name+", which holds the API's routes: send the command on the bus instead")
				}
			}
			return true
		})
		if replayed {
			left = append(left, owner)
		}
	}
	if ht != "" && !htLeft && !testHelpers[dir] {
		found = append(found, fset.Position(f.Package).Filename+": imports net/http/httptest (as "+ht+"): the deck makes no request to itself; send the command on the bus")
	}
	return found, left
}

func recvType(e ast.Expr) string {
	if s, ok := e.(*ast.StarExpr); ok {
		e = s.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func slicesContains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// Server.Dispatch is gone, and nothing in the deck's own code replays a
// call through the API in its place (see replays for what that means and
// what it can't see): every transport sends its command or query on the
// bus. The places still left are named in replayLeft, and a row for a
// place that no longer replays fails too.
func TestTheAPIIsNeverReplayed(t *testing.T) {
	if _, ok := reflect.TypeFor[*Server]().MethodByName("Dispatch"); ok {
		t.Error("Server.Dispatch is back: send the command on the bus instead")
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	n := 0
	backend, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"../../..", "../../../../cmd"} {
		err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			n++
			abs, err := filepath.Abs(filepath.Dir(path))
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(backend, abs)
			if err != nil {
				return err
			}
			found, left := replays(fset, filepath.ToSlash(rel), f)
			for _, x := range found {
				t.Error(x)
			}
			for _, x := range left {
				seen[x] = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 200 {
		t.Fatalf("read only %d files", n)
	}
	for name := range replayLeft {
		if !seen[name] {
			t.Errorf("%s no longer replays a call through the API: take its row out of replayLeft", name)
		}
	}
}

// Each way a replay could come back is seen, under any name and in any
// package; the deck's own wiring is not.
func TestReplayGuardSeesEachWayBack(t *testing.T) {
	const writer = "type w struct{ h http.Header; code int; b []byte }\nfunc (x *w) Header() http.Header { return x.h }\nfunc (x *w) Write(b []byte) (int, error) { x.b = append(x.b, b...); return len(b), nil }\nfunc (x *w) WriteHeader(c int) { x.code = c }\n"
	for _, c := range []struct {
		name, dir, src string
		replays        bool
	}{
		{"a Dispatch under another name", "internal/infrastructure/httpserver/server", `import ("net/http/httptest"; "strings")
func (s *Server) relay(m, p string) int { r := httptest.NewRequest(m, p, strings.NewReader("")); w := httptest.NewRecorder(); s.api().ServeHTTP(w, r); return w.Code }`, true},
		{"httptest under another name, through the dashboard", "internal/infrastructure/httpserver/server", `import (ht "net/http/httptest"; "strings")
func (s *Server) relay(m, p string) int { w := ht.NewRecorder(); s.LocalHandler().ServeHTTP(w, ht.NewRequest(m, p, strings.NewReader(""))); return w.Code }`, true},
		{"a writer of its own and the API", "internal/infrastructure/httpserver/server", "import \"net/http\"\n" + writer + `func (s *Server) relay(r *http.Request) int { x := &w{h: http.Header{}}; s.api().ServeHTTP(x, r); return x.code }`, true},
		{"a writer of its own and the network listener", "internal/infrastructure/httpserver/server", "import \"net/http\"\n" + writer + `func (s *Server) DispatchCall(r *http.Request) int { x := &w{h: http.Header{}}; s.DeviceHandler().ServeHTTP(x, r); return x.code }`, true},
		{"a writer of its own and the dashboard, in cmd", "cmd/agentctl", "import \"net/http\"\n" + writer + `func relay(srv interface{ LocalHandler() http.Handler }, r *http.Request) int { x := &w{h: http.Header{}}; srv.LocalHandler().ServeHTTP(x, r); return x.code }`, true},
		{"a route's handler with a writer of its own", "internal/infrastructure/httpserver/server", "import \"net/http\"\n" + writer + `func (s *Server) relay(r *http.Request) int { x := &w{h: http.Header{}}; s.events(x, r); return x.code }`, true},
		{"the API as a method value", "internal/infrastructure/httpserver/server", `func (s *Server) relay() { routes := s.api; _ = routes }`, true},
		{"the routes in a package-level func", "internal/infrastructure/httpserver/server", `var relay = func(s *Server) any { return s.apiRoutes() }`, true},
		{"the HTTP adapter's routes on a mux of its own", "internal/infrastructure/httpserver/server", `import ("net/http"; "github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver")
func (s *Server) relay() { m := http.NewServeMux(); httpserver.Routes(m, httpserver.Deps{}) }`, true},
		{"another machine's routes reused", "internal/infrastructure/httpserver/server", `func (s *Server) relay() any { return s.runMux }`, true},
		{"a call from another machine replayed again", "internal/infrastructure/httpserver/server", `import ("bytes"; "net/http/httptest"; "github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/node")
func (s *Server) runFromMachine(from devices.Device, c node.Call) (int, []byte) { w := httptest.NewRecorder(); s.audited(deviceCaller(from), s.apiRoutes()).ServeHTTP(w, httptest.NewRequest(c.Method, c.Path, bytes.NewReader(c.Body))); return w.Code, w.Body.Bytes() }`, true},
		{"a call from another machine on the routes built once", "internal/infrastructure/httpserver/server", `func (s *Server) runFromMachine() { s.runOnce.Do(func() { s.runMux = s.apiRoutes() }) }`, true},
		{"httptest in a package whose name ends in test", "internal/sneaktest", `import "net/http/httptest"
var _ = httptest.NewRecorder`, true},
		{"httptest inside a listener", "internal/infrastructure/httpserver/server", `import "net/http/httptest"
func (s *Server) UnixHandler(lc LocalController) any { _ = httptest.NewRecorder(); return s.api() }`, true},
		{"a func called Dispatch in another package", "internal/infrastructure/decklink", `func Dispatch() {}`, true},
		{"the network listener handed to its socket", "internal/app", `func (m *WebModule) listen() { _ = m.Handlers.DeviceHandler(); _ = m.Handlers.LocalHandler() }`, false},
		{"the routes the API builds", "internal/app/listeners", `func (h *Handlers) api() any { return h.apiRoutes() }`, false},
		{"the API built in the server again", "internal/infrastructure/httpserver/server", `func (s *Server) api() any { return s.apiRoutes() }`, true},
		{"the updatetest helpers", "internal/infrastructure/update/updatetest", `import "net/http/httptest"
var _ = httptest.NewServer`, false},
	} {
		fset := token.NewFileSet()
		pkg := filepath.Base(c.dir)
		if c.dir == "cmd/agentctl" {
			pkg = "main"
		}
		f, err := parser.ParseFile(fset, "sneak.go", "package "+pkg+"\n"+c.src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		found, _ := replays(fset, c.dir, f)
		if (len(found) > 0) != c.replays {
			t.Errorf("%s: seen %q, want a replay: %v", c.name, found, c.replays)
		}
	}
}
