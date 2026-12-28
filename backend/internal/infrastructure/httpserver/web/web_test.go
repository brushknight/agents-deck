package web_test

import (
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/app/listeners"

	"github.com/brushknight/agents-deck/backend/internal/application/store"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/server"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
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
	s := &server.Server{Store: store.New(nil, "test", "0"), Static: web.Static(), WebSessions: httpserver.SessionsWith("x", "k"), LocalAddr: "127.0.0.1:7340"}
	h := (&listeners.Handlers{Server: s}).LocalHandler()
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
	// Each stylesheet names its fonts relative to its own folder.
	_ = fs.WalkDir(web.Static(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".css") {
			return err
		}
		css, _ := fs.ReadFile(web.Static(), p)
		for _, m := range regexp.MustCompile(`url\("([^"]+)"\)`).FindAllStringSubmatch(string(css), -1) {
			if _, err := fs.Stat(web.Static(), path.Join(path.Dir(p), m[1])); err != nil {
				t.Errorf("%s names %s: %v", p, m[1], err)
			}
		}
		return nil
	})
	if c := get(t, h, "/fixture.json").Code; c != 404 {
		t.Errorf("fixture.json: %d", c)
	}
}

// scripts: every script the dashboard serves, in its folders too.
func scripts(t *testing.T) []string {
	t.Helper()
	var out []string
	err := fs.WalkDir(web.Static(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".js") {
			out = append(out, p)
		}
		return err
	})
	if err != nil || len(out) < 10 {
		t.Fatalf("scripts: %v, %d found", err, len(out))
	}
	return out
}

// The page has no inline script or style: the dashboard's CSP allows neither.
func TestNoInlineCode(t *testing.T) {
	b, _ := fs.ReadFile(web.Static(), "settings.html")
	html := string(b)
	if regexp.MustCompile(`<script(?:\s[^>]*)?>[^<]`).MatchString(html) || strings.Contains(html, "<style") || strings.Contains(html, " style=") {
		t.Error("settings.html has inline script or style")
	}
	// A script builds its elements with the DOM (atoms/dom.js h and sv),
	// never from a string: a name or a message from the service would be
	// read as markup. What still does is on layers_allowlist.txt ("uses
	// innerHTML") until it moves.
	allow := webAllowlist(t)
	maps := 0
	for _, name := range scripts(t) {
		js, _ := fs.ReadFile(web.Static(), name)
		inner := stringMarkupRe.MatchString(string(js))
		entry := name + " uses innerHTML"
		switch {
		case inner && !allow[entry]:
			t.Errorf("%s builds HTML from strings", name)
		case !inner && allow[entry]:
			t.Errorf("layers_allowlist.txt: %q is no longer needed: delete the line", entry)
		}
		if strings.Contains(string(js), "setAttribute('style'") {
			t.Errorf("%s sets style attributes", name)
		}
		// The map, with no exception: no markup from a string at all, not
		// even the deck's own drawings parsed (DOMParser, svgNode), and no
		// markup written in a string. Agents' titles, folders and branches
		// go on the map as text only.
		if !mapScript(name) {
			continue
		}
		maps++
		src := source(t, name)
		if allow[entry] {
			t.Errorf("layers_allowlist.txt: %q: the map may not build HTML from strings", entry)
		}
		if m := parsedMarkupRe.FindString(src); m != "" {
			t.Errorf("%s uses %s: the map builds its elements with the DOM", name, m)
		}
		if m := markupInStringRe.FindString(src); m != "" {
			t.Errorf("%s writes markup in a string (%s): build it with h or sv", name, strings.TrimSpace(m))
		}
	}
	if maps < 10 {
		t.Errorf("only %d of the map's scripts found", maps)
	}
}

var (
	// stringMarkupRe: an element's markup set from a string.
	stringMarkupRe = regexp.MustCompile(`\.(?:innerHTML|outerHTML)\b|\binsertAdjacentHTML\b|\bcreateContextualFragment\b|\bdocument\s*\.\s*write(?:ln)?\b`)
	// parsedMarkupRe: markup parsed into elements.
	parsedMarkupRe = regexp.MustCompile(`\bDOMParser\b|\bsvgNode\b|\bparseFromString\b|` + stringMarkupRe.String())
	// markupInStringRe: a tag written in a string: '<svg ', "<path", `<span>`.
	markupInStringRe = regexp.MustCompile("['\"`]\\s*<\\s*/?\\s*[A-Za-z][A-Za-z0-9-]*[\\s/>]")
)

// mapScript: one of the agent map's scripts (pages/MapPage.js, its
// organisms, molecules, atoms, rules and art): any file named for the map,
// and the half chroma it draws idle agents in.
func mapScript(name string) bool {
	base := strings.ToLower(path.Base(name))
	return strings.Contains(base, "map") || base == "halftint.js" || base == "halfchroma.js"
}

// The scripts parse (node --check), when node is installed.
func TestScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	for _, name := range scripts(t) {
		b, err := fs.ReadFile(web.Static(), name)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, strings.ReplaceAll(strings.TrimSuffix(name, ".js"), "/", "_")+".mjs") // all are ES modules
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
	js, _ := fs.ReadFile(web.Static(), "main.js")
	if !strings.Contains(string(js), "window.agentsDeckApp") || !strings.Contains(string(js), "AgentsDeckApp") {
		t.Error("main.js doesn't know when it runs in the app")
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
	js, _ := fs.ReadFile(web.Static(), "pages/HomePage.js")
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
	for _, name := range scripts(t) {
		js, _ := fs.ReadFile(web.Static(), name)
		for i, line := range strings.Split(string(js), "\n") {
			if bad.MatchString(line) {
				t.Errorf("%s:%d sets a style attribute, which the CSP drops: %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// The tokens come first: settings.html links tokens.css, then the base
// rules and fonts, then the page's own stylesheet. A colour that equals a
// token exactly is written as the token's custom property, in every
// stylesheet but tokens.css itself (docs/frontend.md, "Design tokens").
func TestColoursUseTokens(t *testing.T) {
	html, _ := fs.ReadFile(web.Static(), "settings.html")
	sheets := regexp.MustCompile(`<link rel="stylesheet" href="\./([^"]+)">`).FindAllStringSubmatch(string(html), -1)
	want := []string{"tokens/tokens.css", "tokens/base.css", "settings.css"}
	for i, w := range want {
		if i >= len(sheets) || sheets[i][1] != w {
			t.Fatalf("settings.html: stylesheet %d is not %s (the order: %v, then the components')", i+1, w, want)
		}
	}
	tokens, err := fs.ReadFile(web.Static(), "tokens/tokens.css")
	if err != nil {
		t.Fatal(err)
	}
	byValue := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+):\s*(#[0-9A-Fa-f]{6})\s*;`).FindAllStringSubmatch(string(tokens), -1) {
		byValue[strings.ToUpper(m[2])] = m[1]
	}
	if len(byValue) < 20 {
		t.Fatalf("tokens.css has %d colours", len(byValue))
	}
	hex := regexp.MustCompile(`#[0-9A-Fa-f]{6}\b`)
	_ = fs.WalkDir(web.Static(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".css") || p == "tokens/tokens.css" {
			return err
		}
		css, _ := fs.ReadFile(web.Static(), p)
		for i, line := range strings.Split(string(css), "\n") {
			for _, c := range hex.FindAllString(line, -1) {
				if name, ok := byValue[strings.ToUpper(c)]; ok {
					t.Errorf("%s:%d writes %s: use var(%s)", p, i+1, c, name)
				}
			}
		}
		return nil
	})
}
