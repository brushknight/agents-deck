package archtest

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestLayers reads every package of the backend and checks its imports
// against the layer rules (docs/architecture.md, "The import rule").
func TestLayers(t *testing.T) {
	pkgs, err := load("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) < 10 {
		t.Fatalf("found only %d packages: is the test running from internal/archtest?", len(pkgs))
	}
	allow, err := readAllowlist("allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range check(pkgs, allow) {
		t.Error(p)
	}
	for _, p := range staleRows(pkgs) {
		t.Error(p)
	}
}

// staleRows reports a row of standing whose package is gone: the table
// shrinks the way the allowlist does.
func staleRows(pkgs []pkg) []string {
	loaded := map[string]bool{}
	for _, p := range pkgs {
		loaded[p.path] = true
	}
	var out []string
	for path := range standing {
		if !loaded[path] {
			out = append(out, fmt.Sprintf("layers_test.go: %q is no package any more: delete its row in standing", path))
		}
	}
	sort.Strings(out)
	return out
}

// pkg is one package of the module: its path inside the module
// ("internal/infrastructure/daemon"), what its non-test files import (module packages by
// their path inside the module, the rest as written), whether they read
// the clock (time.Now, time.Since, time.Until, or a dot import of "time") and
// whether they use os.Rename.
type pkg struct {
	path    string
	imports []string
	timeNow bool
	renames bool
	// mod marks the imports that had the module prefix, so an import of a
	// module package the test does not read is not taken for the standard library.
	mod map[string]bool
}

// load parses the non-test Go files of the module at root. Build tags are
// ignored, so a package's imports are those of all its files together.
func load(root string) ([]pkg, error) {
	mod, err := modulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	byDir := map[string]*pkg{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if file != root && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		p := byDir[rel]
		if p == nil {
			p = &pkg{path: rel, mod: map[string]bool{}}
			byDir[rel] = p
		}
		timeName, osName := "", ""
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			switch path {
			case "time":
				timeName = "time"
				if imp.Name != nil {
					timeName = imp.Name.Name
				}
			case "os":
				osName = "os"
				if imp.Name != nil {
					osName = imp.Name.Name
				}
			}
			if rest, ok := strings.CutPrefix(path, mod+"/"); ok {
				path = rest
				p.mod[path] = true
			}
			if !slices.Contains(p.imports, path) {
				p.imports = append(p.imports, path)
			}
		}
		if timeName == "." || timeName != "" && timeName != "_" && uses(f, timeName, "Now", "Since", "Until") {
			p.timeNow = true
		}
		if osName == "." || osName != "" && osName != "_" && uses(f, osName, "Rename") {
			p.renames = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var pkgs []pkg
	for _, p := range byDir {
		sort.Strings(p.imports)
		pkgs = append(pkgs, *p)
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].path < pkgs[j].path })
	return pkgs, nil
}

// uses says whether the file uses one of names from the package imported as
// pkgName, called or as a value (now: time.Now, rename = os.Rename).
func uses(f *ast.File, pkgName string, names ...string) bool {
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if found {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == pkgName && slices.Contains(names, sel.Sel.Name) {
			found = true
		}
		return true
	})
	return found
}

func modulePath(gomod string) (string, error) {
	b, err := os.ReadFile(gomod)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest), nil
		}
	}
	return "", fmt.Errorf("%s: no module line", gomod)
}

// entry is one line of allowlist.txt: "a -> b" (a imports b), "a calls
// time.Now" or "a calls os.Rename".
type entry struct {
	key  string
	line int
}

// readAllowlist reads one entry per line; "#" starts a comment.
func readAllowlist(file string) ([]entry, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []entry
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line, _, _ := strings.Cut(sc.Text(), "#")
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, entry{key: line, line: n})
		}
	}
	return out, sc.Err()
}

func importKey(from, to string) string { return from + " -> " + to }
func timeNowKey(p string) string       { return p + " calls time.Now" }
func renameKey(p string) string        { return p + " calls os.Rename" }

// within says whether p is dir or a package below it.
func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

func withinAny(p string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(d string) bool { return within(p, d) })
}

// layerOf gives a package's layer: from its folder, else from its row in standing.
// strict is true for packages in the target folders.
func layerOf(p string) (l layer, strict bool) {
	for _, f := range folders {
		if within(p, f.prefix) {
			return f.layer, true
		}
	}
	return standing[p], false
}

func isStd(imp string) bool {
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}

// rule says which rule the import from -> to breaks, or "" if none.
// to is a module package (path inside the module) when local is true.
func rule(from, to string, local bool) string {
	fl, _ := layerOf(from)
	if local && withinAny(to, linkpb) && !withinAny(from, linkpbUsers) {
		return "only the Deck Link adapter imports linkpb"
	}
	if !local {
		switch {
		case fl != domain && fl != application:
			return ""
		case !isStd(to):
			return fmt.Sprintf("%s imports the standard library only, not other modules", fl)
		case withinAny(to, banned):
			return fmt.Sprintf("%s never imports %s", fl, to)
		case fl == domain && withinAny(to, domainBanned):
			return fmt.Sprintf("domain never imports %s: files, the network and the system sit behind ports", to)
		}
		return ""
	}
	tl, _ := layerOf(to)
	switch fl {
	case domain:
		if tl != domain {
			return fmt.Sprintf("domain imports only domain, not %s", tl)
		}
	case application:
		if tl != domain && tl != application {
			return fmt.Sprintf("application imports only domain and application, not %s", tl)
		}
	case infrastructure:
		if tl == app {
			return "only cmd imports app"
		}
		for _, tr := range transports {
			if within(to, tr) && !within(from, tr) {
				return fmt.Sprintf("a transport (%s) is imported only by app", tr)
			}
		}
	}
	return ""
}

// check returns one message per problem: a package with no layer, an import
// that breaks a rule and is not allowed, an allowlist line that is wrong or
// no longer needed.
func check(pkgs []pkg, allow []entry) []string {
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
		l, _ := layerOf(p.path)
		if l == 0 {
			problems = append(problems, fmt.Sprintf("%s has no layer: move it into internal/{domain,application,infrastructure,app}, or give it a row in layers_test.go", p.path))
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

	allowed, seen := map[string]bool{}, map[string]bool{}
	for _, e := range allow {
		from, _, _ := strings.Cut(e.key, " ")
		switch {
		case !strings.Contains(e.key, " -> ") && !strings.HasSuffix(e.key, " calls time.Now") && !strings.HasSuffix(e.key, " calls os.Rename"):
			problems = append(problems, fmt.Sprintf("allowlist.txt:%d: %q is not \"a -> b\", \"a calls time.Now\" or \"a calls os.Rename\"", e.line, e.key))
		case seen[e.key]:
			problems = append(problems, fmt.Sprintf("allowlist.txt:%d: %q is listed twice: delete this line", e.line, e.key))
		case func() bool { _, s := layerOf(from); return s }():
			problems = append(problems, fmt.Sprintf("allowlist.txt:%d: %q: packages in the new folders get no allowlist entries; fix the import instead", e.line, e.key))
		case broken[e.key] == "":
			problems = append(problems, fmt.Sprintf("allowlist.txt:%d: %q is no longer needed: delete this line", e.line, e.key))
		default:
			allowed[e.key] = true
		}
		seen[e.key] = true
	}

	keys := make([]string, 0, len(broken))
	for k := range broken {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !allowed[k] {
			problems = append(problems, fmt.Sprintf("%s: %s (see docs/architecture.md; the allowlist only shrinks)", k, broken[k]))
		}
	}
	return problems
}
