package web_test

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/httpserver/web"
)

var (
	codeSpanRe = regexp.MustCompile("`([^`]+)`")
	webPathRe  = regexp.MustCompile(`^[a-z]+/[A-Za-z0-9*]+\.js$`)
	jsNameRe   = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)
)

// webOwner: one web file the registry names for a concept, the names after
// it (`pages/hatching.js` `Hatching`), and whether it is marked (not built).
type webOwner struct {
	concept, file string
	names         []string
	notBuilt      bool
}

// webOwners reads the web column of the registry in docs/ui-concepts.md
// (its first table).
func webOwners(t *testing.T, doc string) []webOwner {
	t.Helper()
	_, reg, ok := strings.Cut(doc, "## The registry")
	if !ok {
		t.Fatal("docs/ui-concepts.md: no registry")
	}
	reg, _, _ = strings.Cut(reg, "\n## ")
	var out []webOwner
	for _, line := range strings.Split(reg, "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 4 || strings.TrimSpace(cells[1]) == "concept" || strings.HasPrefix(strings.TrimSpace(cells[1]), "---") {
			continue
		}
		concept, web := strings.TrimSpace(cells[1]), cells[2]
		spans := codeSpanRe.FindAllStringSubmatchIndex(web, -1)
		for i, m := range spans {
			text := web[m[2]:m[3]]
			if !webPathRe.MatchString(text) {
				continue
			}
			o := webOwner{concept: concept, file: text}
			end := len(web)
			if i+1 < len(spans) {
				end = spans[i+1][0]
			}
			o.notBuilt = strings.Contains(web[m[1]:end], "(not built)")
			// The names right after the path, with only spaces between.
			prev := m[1]
			for _, n := range spans[i+1:] {
				name := web[n[2]:n[3]]
				if strings.TrimSpace(web[prev:n[0]]) != "" || !jsNameRe.MatchString(name) {
					break
				}
				o.names = append(o.names, name)
				prev = n[1]
			}
			out = append(out, o)
		}
	}
	return out
}

// Each web owner in the registry (docs/ui-concepts.md) is there and exports
// the concept's component: a PascalCase file exports the function it is
// named after, and a name written after a path (`pages/hatching.js`
// `Hatching`) is exported by that file. A row marked "(not built)" has no
// file yet, and says so until it has. The Flutter owners are checked by
// architecture_test.dart in the Flutter packages.
func TestConceptOwners(t *testing.T) {
	b, err := os.ReadFile("../../../../../docs/ui-concepts.md")
	if err != nil {
		t.Fatal(err)
	}
	owners := webOwners(t, string(b))
	if len(owners) < 30 {
		t.Fatalf("docs/ui-concepts.md: %d web owners found in the registry", len(owners))
	}
	for _, o := range owners {
		files := []string{o.file}
		if strings.Contains(o.file, "*") {
			files, _ = fs.Glob(web.Static(), o.file)
			if len(files) == 0 {
				t.Errorf("docs/ui-concepts.md: %s: no file matches %s", o.concept, o.file)
			}
		}
		for _, f := range files {
			src, err := fs.ReadFile(web.Static(), f)
			switch {
			case err != nil && o.notBuilt:
				continue
			case err != nil:
				t.Errorf("docs/ui-concepts.md: %s: %s is not there: point the row at the file that draws it, or mark it \"(not built)\"", o.concept, f)
				continue
			case o.notBuilt:
				t.Errorf("docs/ui-concepts.md: %s: %s is there now: drop \"(not built)\"", o.concept, f)
			}
			names := o.names
			if base := strings.TrimSuffix(path.Base(f), ".js"); pascalRe.MatchString(path.Base(f)) {
				names = append([]string{base}, names...)
			}
			for _, n := range names {
				if !regexp.MustCompile(`\bexport\s+(?:async\s+)?(?:function|const|let|class)\s+` + regexp.QuoteMeta(n) + `\b`).Match(src) {
					t.Errorf("docs/ui-concepts.md: %s: %s doesn't export %s", o.concept, f, n)
				}
			}
		}
	}
}
