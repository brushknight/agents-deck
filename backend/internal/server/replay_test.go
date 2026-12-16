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
	"github.com/brushknight/agents-deck/backend/internal/devices"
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
		s.auditRefused(d, method, u.Path, need)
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

// replayLeft is each place in the deck's own code that still runs a call
// by replaying it through the API's routes, and why. When the last one
// goes, its row goes too.
var replayLeft = map[string]string{
	"server.runFromMachine": "a call another machine sent runs on the API's routes; it moves onto the bus next (T04b)",
}

// listenerFuncs build the API's routes for a listener: only they, and the
// API itself, may build them.
var listenerFuncs = map[string]bool{
	"server.DeviceHandler": true, "server.LocalHandler": true, "server.UnixHandler": true, "server.webHandler": true,
	"server.api": true,
}

// Server.Dispatch is gone, and nothing in the deck's own code replays a
// call through the API in its place: every transport sends its command or
// query on the bus. Nothing builds the API's routes but the listeners;
// nothing makes an in-process request (net/http/httptest); no function
// is called Dispatch or sharedAPI. The places still left are named in
// replayLeft, and a row for a place that no longer replays fails too.
func TestTheAPIIsNeverReplayed(t *testing.T) {
	if _, ok := reflect.TypeFor[*Server]().MethodByName("Dispatch"); ok {
		t.Error("Server.Dispatch is back: send the command on the bus instead")
	}
	seen := map[string]bool{}
	fset := token.NewFileSet()
	n := 0
	for _, root := range []string{"..", "../../cmd"} {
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
			testHelper := strings.HasSuffix(f.Name.Name, "test") // a package of test helpers (updatetest)
			for _, im := range f.Imports {
				if p, _ := strconv.Unquote(im.Path.Value); p == "net/http/httptest" && !testHelper && !replaysOnly(f) {
					t.Errorf("%s imports net/http/httptest: the deck makes no request to itself; send the command on the bus", path)
				}
			}
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok {
					continue
				}
				name := f.Name.Name + "." + fn.Name.Name
				switch fn.Name.Name {
				case "Dispatch", "sharedAPI":
					t.Errorf("%s: %s is back: send the command on the bus instead", fset.Position(fn.Pos()), name)
				}
				if fn.Body == nil || listenerFuncs[name] || testHelper {
					continue
				}
				replays := false
				ast.Inspect(fn.Body, func(x ast.Node) bool {
					if c, ok := x.(*ast.CallExpr); ok {
						if sel, ok := c.Fun.(*ast.SelectorExpr); ok && f.Name.Name == "server" &&
							(sel.Sel.Name == "api" || sel.Sel.Name == "apiRoutes") {
							replays = true
						}
					}
					if sel, ok := x.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok && id.Name == "httptest" {
							replays = true
						}
					}
					return true
				})
				if !replays {
					continue
				}
				seen[name] = true
				if replayLeft[name] == "" {
					t.Errorf("%s: %s replays a call through the API's routes: send the command on the bus instead", fset.Position(fn.Pos()), name)
				}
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

// replaysOnly: every use of httptest in f is in a function replayLeft
// names, so its import is accounted for there.
func replaysOnly(f *ast.File) bool {
	ok := true
	for _, d := range f.Decls {
		fn, isFn := d.(*ast.FuncDecl)
		left := isFn && replayLeft[f.Name.Name+"."+fn.Name.Name] != ""
		ast.Inspect(d, func(x ast.Node) bool {
			if sel, isSel := x.(*ast.SelectorExpr); isSel {
				if id, isID := sel.X.(*ast.Ident); isID && id.Name == "httptest" && !left {
					ok = false
				}
			}
			return true
		})
	}
	return ok
}
