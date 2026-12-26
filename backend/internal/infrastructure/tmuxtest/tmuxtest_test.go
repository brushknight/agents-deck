package tmuxtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/infrastructure/tmux"
)

// Only a test's own server can be ended: never the deck's default, nor
// any name a test didn't make.
func TestEndServerRefusesTheDecksServer(t *testing.T) {
	for _, name := range []string{tmux.DefaultSocket, "", "mine", Prefix, "x" + Prefix + "1"} {
		if check(name) == nil {
			t.Errorf("%q: let through", name)
		}
	}
	if err := check(Prefix + "k42"); err != nil {
		t.Error(err)
	}
}

// Own's cleanup ends the server it named, even when the test points
// tmux.Socket elsewhere (the deck's default) before it ends.
func TestOwnEndsItsOwnServerByName(t *testing.T) {
	old := tmux.Socket
	defer func() { tmux.Socket = old }()
	var name string
	t.Run("inner", func(t *testing.T) {
		name = Own(t, "own")
		if tmux.Socket != name || !strings.HasPrefix(name, Prefix) {
			t.Fatalf("socket %q, name %q", tmux.Socket, name)
		}
		tmux.Socket = tmux.DefaultSocket // the test lost its server's name
	})
	if tmux.Socket != old {
		t.Errorf("socket after the test: %q", tmux.Socket)
	}
}

// No test outside internal/infrastructure/tmux runs tmux itself: exec of tmux.Bin or of
// "tmux" goes around the guard, so it goes through EndServer (here) or the
// tmux package instead.
func TestNoTestRunsTmuxItself(t *testing.T) {
	root := filepath.Join("..", "..", "..") // backend
	own := filepath.Join(root, "internal", "tmux")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (path == own || path != root && strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || len(c.Args) == 0 {
				return true
			}
			fn, ok := c.Fun.(*ast.SelectorExpr)
			if !ok || fn.Sel.Name != "Command" && fn.Sel.Name != "CommandContext" && fn.Sel.Name != "StartProcess" && fn.Sel.Name != "Exec" {
				return true
			}
			for _, a := range c.Args {
				if runsTmux(a) {
					t.Errorf("%s: runs tmux itself; use tmuxtest.Own or tmuxtest.EndServer", fset.Position(c.Pos()))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func runsTmux(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		return ok && x.Name == "tmux" && e.Sel.Name == "Bin"
	case *ast.BasicLit:
		s, err := strconv.Unquote(e.Value)
		return err == nil && (s == "tmux" || strings.HasSuffix(s, "/tmux"))
	}
	return false
}
