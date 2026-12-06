package web_test

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/server"
	"github.com/brushknight/agents-deck/backend/internal/store"
	"github.com/brushknight/agents-deck/backend/internal/web"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "127.0.0.1:7340"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Every page and every file it loads is served by the dashboard listener.
func TestPagesAndFilesServed(t *testing.T) {
	s := &server.Server{Store: store.New("", "test", "0"), Static: web.Static(), WebSession: "x", LocalAddr: "127.0.0.1:7340"}
	h := s.LocalHandler()
	for _, page := range []string{"/", "/settings", "/settings/"} {
		w := get(t, h, page)
		if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("%s: %d %s", page, w.Code, w.Header().Get("Content-Type"))
		}
		// Every local file the page refers to.
		for _, m := range regexp.MustCompile(`(?:href|src)="\./([^"]+)"`).FindAllStringSubmatch(w.Body.String(), -1) {
			if c := get(t, h, "/"+m[1]).Code; c != 200 {
				t.Errorf("%s loads %s: %d", page, m[1], c)
			}
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") {
			t.Errorf("%s: no CSP", page)
		}
	}
	// One app: the deck (Home) and its settings are the same page.
	if get(t, h, "/").Body.String() != get(t, h, "/settings").Body.String() {
		t.Error("/ and /settings serve different pages")
	}
	if !strings.Contains(get(t, h, "/").Body.String(), `href="#home"`) {
		t.Error("the page has no way to Home, the deck")
	}
	// Every static file, and the fonts the stylesheets name.
	_ = fs.WalkDir(web.Static(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == "fixture.json" {
			return err
		}
		if c := get(t, h, "/"+p).Code; c != 200 {
			t.Errorf("/%s: %d", p, c)
		}
		return nil
	})
	css, _ := fs.ReadFile(web.Static(), "settings.css")
	for _, m := range regexp.MustCompile(`url\("\./([^"]+)"\)`).FindAllStringSubmatch(string(css), -1) {
		if _, err := fs.Stat(web.Static(), m[1]); err != nil {
			t.Errorf("settings.css names %s: %v", m[1], err)
		}
	}
	if c := get(t, h, "/fixture.json").Code; c != 404 {
		t.Errorf("fixture.json: %d", c)
	}
}

// The page has no inline script or style: the dashboard's CSP allows neither.
func TestNoInlineCode(t *testing.T) {
	b, _ := fs.ReadFile(web.Static(), "settings.html")
	html := string(b)
	if regexp.MustCompile(`<script(?:\s[^>]*)?>[^<]`).MatchString(html) || strings.Contains(html, "<style") || strings.Contains(html, " style=") {
		t.Error("settings.html has inline script or style")
	}
	for _, name := range []string{"settings.js", "deck-core.js", "pets.js", "pet-poses.js"} {
		js, _ := fs.ReadFile(web.Static(), name)
		if strings.Contains(string(js), ".innerHTML") || strings.Contains(string(js), "setAttribute('style'") {
			t.Errorf("%s builds HTML from strings or sets style attributes", name)
		}
	}
}

// The scripts parse (node --check), when node is installed.
func TestScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	for _, name := range []string{"settings.js", "deck-core.js", "pets.js", "pet-poses.js"} {
		b, err := fs.ReadFile(web.Static(), name)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, strings.TrimSuffix(name, ".js")+".mjs") // both are ES modules
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(node, "--check", p).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}

// The page knows when it runs in the app's own window. Home, the deck, is
// the first page and counts the agents that need you; there is no separate
// way "back to the deck".
func TestInAppAndHome(t *testing.T) {
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	if !regexp.MustCompile(`<div class="grp">Deck</div>\s*<a href="#home" data-page="home"[^>]*>(?s:.*?)<span>Home</span><span class="nb" id="n-home"`).Match(html) {
		t.Error("Home isn't the first page, with the count of agents that need you")
	}
	if strings.Contains(string(html), "Back to the deck") {
		t.Error("a way back to the deck, which is Home now")
	}
	js, _ := fs.ReadFile(web.Static(), "settings.js")
	if !strings.Contains(string(js), "window.agentsDeckApp") || !strings.Contains(string(js), "AgentsDeckApp") {
		t.Error("settings.js doesn't know when it runs in the app")
	}
	// The critters keep still for reduced motion, the propeller too.
	css, _ := fs.ReadFile(web.Static(), "settings.css")
	if !regexp.MustCompile(`prefers-reduced-motion: reduce\) \{ \.spin \.hp \{ animation: none; \} \}`).Match(css) ||
		!strings.Contains(string(css), "@media (prefers-reduced-motion: reduce) { .dk svg *, .dk svg { animation: none !important; }") {
		t.Error("settings.css moves critters for reduced motion")
	}
}

// Home's tile function is used as a callback (agents.map(tileFor)), so it
// takes the agent only: a second parameter would get the index and break
// Home's By project view and leaving Panel view.
func TestTileForTakesTheAgentOnly(t *testing.T) {
	js, _ := fs.ReadFile(web.Static(), "settings.js")
	if !regexp.MustCompile(`const tileFor = \(a\) => `).Match(js) {
		t.Error("tileFor must take the agent only")
	}
	if regexp.MustCompile(`function tileFor\(`).Match(js) {
		t.Error("tileFor is declared again with other parameters")
	}
}

// TestNoInlineStyleAttributes: the dashboard's CSP (style-src 'self') drops
// style attributes, so the scripts set styles through element.style or
// classes only.
func TestNoInlineStyleAttributes(t *testing.T) {
	bad := regexp.MustCompile(`[{,]\s*style:\s*[` + "`" + `'"]|\bstyle="|setAttribute\(\s*['"]style['"]|\.cssText\s*=`)
	names, _ := fs.Glob(web.Static(), "*.js")
	for _, name := range names {
		js, _ := fs.ReadFile(web.Static(), name)
		for i, line := range strings.Split(string(js), "\n") {
			if bad.MatchString(line) {
				t.Errorf("%s:%d sets a style attribute, which the CSP drops: %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// Chips are off: the map shows full tile cards at every zoom. The far-zoom classes (lod1 chips,
// lod2 dots) are only set when CHIPS is on, and CHIPS is off.
func TestMapNoChips(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("static", "map.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	if !regexp.MustCompile(`(?m)^const CHIPS = false;`).MatchString(src) {
		t.Fatal("map.js: CHIPS must be false (full tiles at every zoom)")
	}
	for _, m := range regexp.MustCompile(`classList\.toggle\('lod[12]',[^)]*\)`).FindAllString(src, -1) {
		if !strings.Contains(m, "CHIPS &&") {
			t.Errorf("map.js: %s is set without CHIPS", m)
		}
	}
	if strings.Count(src, "'lod1'")+strings.Count(src, "'lod2'") != 2 {
		t.Errorf("map.js: lod1/lod2 set in more places than the zoom step")
	}
}
