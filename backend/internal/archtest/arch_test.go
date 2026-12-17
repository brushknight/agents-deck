package archtest

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestLayers reads every package of the backend and checks its imports
// against the layer rules (docs/architecture.md, "The import rule"). There
// are no exceptions: a package that breaks a rule fails the test.
func TestLayers(t *testing.T) {
	pkgs, err := load("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) < 10 {
		t.Fatalf("found only %d packages: is the test running from internal/archtest?", len(pkgs))
	}
	for _, p := range check(pkgs) {
		t.Error(p)
	}
}

// TestNoAllowlist: the list of imports allowed to break the rules while
// 0.8.0 moved the packages is gone, and stays gone. Fix the import instead.
func TestNoAllowlist(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(strings.ToLower(e.Name()), "allowlist") {
			t.Errorf("%s: the layer rules have no exceptions; fix the import (docs/architecture.md)", e.Name())
		}
	}
}

func importKey(from, to string) string { return from + " -> " + to }
func timeNowKey(p string) string       { return p + " calls time.Now" }
func renameKey(p string) string        { return p + " calls os.Rename" }

// check returns one message per problem: a package with no layer, or an
// import (or a clock read, or a rename) that breaks a rule.
func check(pkgs []pkg) []string {
	var problems []string
	local := map[string]bool{}
	for _, p := range pkgs {
		local[p.path] = true
	}
	broken := map[string]string{} // key -> why
	for _, p := range pkgs {
		if withinAny(p.path, skipped) {
			continue
		}
		l := layerOf(p.path)
		if l == 0 {
			problems = append(problems, fmt.Sprintf("%s has no layer: move it into internal/{domain,application,infrastructure,app}", p.path))
			continue
		}
		for _, imp := range p.imports {
			if p.mod[imp] && !local[imp] {
				broken[importKey(p.path, imp)] = "imports a module package the test does not read (under testdata, or a _ or . folder)"
				continue
			}
			if why := rule(p.path, imp, local[imp]); why != "" {
				broken[importKey(p.path, imp)] = why
			}
		}
		if p.timeNow && (l == domain || within(p.path, "internal/application/services")) {
			broken[timeNowKey(p.path)] = fmt.Sprintf("%s takes the time from a clock passed in (now func() time.Time)", l)
		}
		if p.renames && !withinAny(p.path, renamers) {
			broken[renameKey(p.path)] = "state files are replaced through filestore.Write, the one atomic writer"
		}
	}
	keys := make([]string, 0, len(broken))
	for k := range broken {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		problems = append(problems, fmt.Sprintf("%s: %s (see docs/architecture.md)", k, broken[k]))
	}
	return problems
}
