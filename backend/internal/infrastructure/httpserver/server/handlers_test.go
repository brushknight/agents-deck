package server

import (
	"crypto/tls"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// The listeners of a server in this package's tests: the handlers the
// composition root builds (handlers_copy_test.go), one set per server, so
// a login code one handler issues is good on the others.
var handlersBy sync.Map // *Server -> *Handlers

func handlersOf(s *Server) *Handlers {
	h, _ := handlersBy.LoadOrStore(s, &Handlers{Server: s})
	return h.(*Handlers)
}

func (s *Server) LocalHandler() http.Handler { return handlersOf(s).LocalHandler() }
func (s *Server) UnixHandler(lc controller.LocalController) http.Handler {
	return handlersOf(s).UnixHandler(lc)
}
func (s *Server) DeviceHandler() http.Handler                { return handlersOf(s).DeviceHandler() }
func (s *Server) TLSConfig(cert tls.Certificate) *tls.Config { return handlersOf(s).TLSConfig(cert) }
func (s *Server) api() http.Handler                          { return handlersOf(s).api() }
func (s *Server) apiRoutes() *http.ServeMux                  { return handlersOf(s).apiRoutes() }
func (s *Server) audited(by access.Caller, h http.Handler) http.Handler {
	return handlersOf(s).audited(by, h)
}

// The copy the tests run is the composition root's, word for word, but for
// the package name in front of the server's names.
func TestHandlersAreTheAppOnes(t *testing.T) {
	const marker = "// ---- the handlers:"
	part := func(file string) string {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		i := strings.Index(string(b), marker)
		if i < 0 {
			t.Fatalf("%s: no line %q", file, marker)
		}
		return string(b[i:])
	}
	app := regexp.MustCompile(`\bserver\.`).ReplaceAllString(part(filepath.Join("..", "..", "..", "app", "listeners", "listeners.go")), "")
	if copied := part("handlers_copy_test.go"); copied != app {
		t.Error("handlers_copy_test.go is not internal/app/listeners/listeners.go any more: copy it again (the part from the marker on, without \"server.\")")
	}
}
