package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWiringStartsNothingItself holds the app's one chokepoint
// (internal/app/run.go): the composition root's files (internal/app and
// its listeners, and serve.go in cmd/agentctl) start no goroutine and make
// no context of their own. They hand their work to r.run, which starts it
// on the root context and waits for it on a stop; only run.go, which is
// that chokepoint, may do either. ranInJobs are the app's files with what
// runs inside a job (its own goroutines and contexts end with it), not
// wiring.
func TestWiringStartsNothingItself(t *testing.T) {
	files, err := filepath.Glob("../app/*.go")
	if err != nil {
		t.Fatal(err)
	}
	more, err := filepath.Glob("../app/listeners/*.go")
	if err != nil {
		t.Fatal(err)
	}
	files = append(append(files, more...), "../../cmd/agentctl/serve.go")
	if len(files) < 12 {
		t.Fatalf("found only %d wiring files: is the test running from internal/archtest?", len(files))
	}
	for _, f := range files {
		base := filepath.Base(f)
		if base == "run.go" || ranInJobs[base] || strings.HasSuffix(base, "_test.go") {
			continue
		}
		for _, p := range wiringProblems(t, f) {
			t.Errorf("%s: %s", base, p)
		}
	}
}

// ranInJobs: the Bluetooth helper's run, the Telegram bridges' deliveries
// and the stall watch.
var ranInJobs = map[string]bool{"bluetooth.go": true, "telegram_bridges.go": true, "watchdog.go": true}

// wiringProblems lists each go statement and context.Background or
// context.TODO call in file, with its line.
func wiringProblems(t *testing.T, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			out = append(out, fset.Position(n.Pos()).String()+": a go statement (hand it to r.run)")
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok && id.Name == "context" && (n.Sel.Name == "Background" || n.Sel.Name == "TODO") {
				out = append(out, fset.Position(n.Pos()).String()+": context."+n.Sel.Name+" (use the root context, r.ctx)")
			}
		}
		return true
	})
	return out
}

// The check finds what it looks for.
func TestWiringProblemsFound(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "wire_made_up.go")
	src := "package main\nimport \"context\"\nfunc f() {\n\tgo g(context.Background())\n}\nfunc g(context.Context) {}\n"
	if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := wiringProblems(t, file); len(got) != 2 {
		t.Fatalf("found %q", got)
	}
}
