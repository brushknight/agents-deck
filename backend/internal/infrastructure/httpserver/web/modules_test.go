package web_test

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"
	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
)

var importRe = regexp.MustCompile(`(?m)^\s*(?:import|export)\s[^;]*?\bfrom\s+'([^']+)'`)

// imports: the files a script imports, as paths in the static folder.
func imports(t *testing.T, name string) []string {
	t.Helper()
	b, err := fs.ReadFile(web.Static(), name)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range importRe.FindAllStringSubmatch(string(b), -1) {
		if !strings.HasPrefix(m[1], "./") && !strings.HasPrefix(m[1], "../") {
			t.Errorf("%s imports %q: imports are relative, with their .js", name, m[1])
			continue
		}
		out = append(out, path.Join(path.Dir(name), m[1]))
	}
	return out
}

// The dashboard's scripts are native ES modules in folders (docs/frontend.md):
// every import names a file that is there, and the dashboard serves each one
// as JavaScript, the stylesheets as CSS, under the same strict CSP as the
// page. A module served as anything else is refused by the browser
// (X-Content-Type-Options: nosniff).
func TestModulesServed(t *testing.T) {
	s := &server.Server{Store: store.New(nil, "test", "0"), Static: web.Static(), WebSession: "x", LocalAddr: "127.0.0.1:7340"}
	h := (&listeners.Handlers{Server: s}).LocalHandler()
	const csp = "default-src 'none'; script-src 'self'; style-src 'self'"
	for _, name := range scripts(t) {
		w := get(t, h, "/"+name)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
			t.Errorf("/%s: %d %q", name, w.Code, w.Header().Get("Content-Type"))
		}
		if !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), csp) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("/%s: CSP %q, nosniff %q", name, w.Header().Get("Content-Security-Policy"), w.Header().Get("X-Content-Type-Options"))
		}
		for _, dep := range imports(t, name) {
			if _, err := fs.Stat(web.Static(), dep); err != nil {
				t.Errorf("%s imports %s, which isn't there", name, dep)
			}
		}
	}
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	sheets := regexp.MustCompile(`<link rel="stylesheet" href="\./([^"]+)">`).FindAllStringSubmatch(string(html), -1)
	if len(sheets) < 2 {
		t.Fatalf("settings.html links %d stylesheets", len(sheets))
	}
	for _, m := range sheets {
		if w := get(t, h, "/"+m[1]); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") {
			t.Errorf("/%s: %d %q", m[1], w.Code, w.Header().Get("Content-Type"))
		}
	}
	// A component's stylesheet beside it is linked by the page: the CSP
	// allows no style element, so nothing else would load it.
	_ = fs.WalkDir(web.Static(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.Contains(p, "/") && strings.HasSuffix(p, ".css") && !strings.Contains(string(html), `href="./`+p+`"`) {
			t.Errorf("%s isn't linked from settings.html", p)
		}
		return err
	})
}

// The layers (docs/frontend.md): rules, atoms, molecules and organisms each
// import only their own layer and the ones below; the art (deck-core.js,
// pets.js) sits under them all. None of them imports the page (settings.js)
// or talks to the service: the page reads and passes the commands down.
// rules draw nothing.
func TestLayers(t *testing.T) {
	rank := map[string]int{"rules": 1, "atoms": 2, "molecules": 3, "organisms": 4}
	layer := func(p string) (string, int) {
		dir, _, ok := strings.Cut(p, "/")
		if !ok {
			if p == "deck-core.js" || p == "pets.js" || p == "pet-poses.js" {
				return "art", 0
			}
			return "page", 9
		}
		if r, ok := rank[dir]; ok {
			return dir, r
		}
		return dir, 9
	}
	talks := regexp.MustCompile(`\bfetch\(|\bEventSource\b|\bXMLHttpRequest\b|\bwindow\.|\blocalStorage\b|\blocation\.`)
	n := 0
	for _, name := range scripts(t) {
		from, fr := layer(name)
		if fr == 0 || fr == 9 {
			continue
		}
		n++
		for _, dep := range imports(t, name) {
			if to, tr := layer(dep); tr > fr {
				t.Errorf("%s (%s) imports %s (%s): a layer imports only its own and the ones below", name, from, dep, to)
			}
		}
		b, _ := fs.ReadFile(web.Static(), name)
		if m := talks.FindString(string(b)); m != "" {
			t.Errorf("%s uses %s: only the page talks to the service and the browser", name, m)
		}
		if from == "rules" && strings.Contains(string(b), "document") {
			t.Errorf("%s touches the document: rules draw nothing", name)
		}
	}
	if n < 10 {
		t.Errorf("only %d layered files found", n)
	}
	// One agent details: the page and the sidebar draw it with the organism.
	js, _ := fs.ReadFile(web.Static(), "settings.js")
	if c := strings.Count(string(js), "AgentDetails("); c != 2 {
		t.Errorf("settings.js calls AgentDetails %d times, want 2 (the page, the sidebar)", c)
	}
	for _, gone := range []string{"function buildAgent", "function buildBar", "function queueBlock", "function agentHead", "function barNumbers"} {
		if strings.Contains(string(js), gone) {
			t.Errorf("settings.js still has %s: the agent details are organisms/AgentDetails.js", gone)
		}
	}
}
