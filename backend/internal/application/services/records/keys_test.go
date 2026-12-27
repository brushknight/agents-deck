package records

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/services/feed"
	"github.com/brushknight/agents-deck/backend/internal/domain/clock"
	"github.com/brushknight/agents-deck/backend/internal/domain/replica"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/feeddb"
)

// Every key the records write or read on the feed is in one of the two
// lists of who may write what (replica.AnyWriter, writer-matters): a new
// key, say a new setting, must say whether a machine may vouch for it in
// its name when it didn't make it for sure. The keys are read from this
// package's code: each call with a collection constant and a key that is
// a constant, a literal, a constant prefix or projectKey(…, "field").
func TestEveryFeedKeyIsClassified(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	consts := map[string]string{}
	var files []*ast.File
	for _, p := range pkgs {
		for _, f := range p.Files {
			files = append(files, f)
			ast.Inspect(f, func(n ast.Node) bool {
				if vs, ok := n.(*ast.ValueSpec); ok {
					for i, name := range vs.Names {
						if i < len(vs.Values) {
							if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
								consts[name.Name], _ = strconv.Unquote(lit.Value)
							}
						}
					}
				}
				return true
			})
		}
	}
	str := func(e ast.Expr) (string, bool) {
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				s, err := strconv.Unquote(x.Value)
				return s, err == nil
			}
		case *ast.Ident:
			s, ok := consts[x.Name]
			return s, ok
		}
		return "", false
	}
	keyOf := func(e ast.Expr) (string, bool) {
		switch x := e.(type) {
		case *ast.BinaryExpr: // a constant prefix and a variable: spotPrefix + g
			if p, ok := str(x.X); ok && x.Op == token.ADD {
				return p + "x", true
			}
		case *ast.CallExpr: // projectKey(id, "name")
			if fn, ok := x.Fun.(*ast.Ident); ok && fn.Name == "projectKey" && len(x.Args) == 2 {
				if f, ok := str(x.Args[1]); ok {
					return "p1/" + f, true
				}
			}
		}
		return str(e)
	}
	seen := 0
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			id, ok := call.Args[0].(*ast.Ident)
			if !ok || !strings.HasPrefix(id.Name, "Coll") {
				return true
			}
			coll, ok := consts[id.Name]
			if !ok {
				return true
			}
			key, ok := keyOf(call.Args[1])
			if !ok {
				return true // a key read back from the feed
			}
			seen++
			if !replica.Classified(coll, key) {
				t.Errorf("%s: %s %q isn't in replica's lists of who may write what (anyWriter or writerMatters)", fset.Position(call.Pos()), coll, key)
			}
			return true
		})
	}
	if seen < 10 {
		t.Fatalf("only %d keys found: the scan is broken", seen)
	}
}

// The lists say what they should for the keys the records use.
func TestWhoMayWriteWhat(t *testing.T) {
	for _, c := range []struct {
		coll, key string
		any       bool
	}{
		{CollProjects, "p1/name", true}, {CollProjects, "p1/tags", true}, {CollProjects, "alias/p0", true},
		{CollLinks, linksKey, true},
		{CollProjects, "p1/folders", false}, {CollMap, spotPrefix + "k3f9a2@studio", false},
		{CollMap, viewKey, false}, {CollSettings, SettingOnAway, false},
		{CollSettings, "somethingNew", false}, {"other", "x", false},
	} {
		if got := replica.AnyWriter(replica.Entry{Collection: c.coll, Key: c.key}); got != c.any {
			t.Errorf("%s %s: any writer %v, want %v", c.coll, c.key, got, c.any)
		}
	}
}

// A write of a key on neither list fails under feed.StrictKeys (set for
// these tests), and is only logged once otherwise.
func TestUnclassifiedWriteFailsInTests(t *testing.T) {
	db, err := feeddb.Open(filepath.Join(t.TempDir(), feeddb.File))
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.UnixMilli(1_800_000_000_000) }
	f, err := feed.New(db, clock.New("studio", now), now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := f.Do(feed.PutOp(CollSettings, "somethingNew", 1)); err == nil {
		t.Fatal("a key on neither list was written")
	}
	feed.StrictKeys.Store(false)
	defer feed.StrictKeys.Store(true)
	if err := f.Do(feed.PutOp(CollSettings, "somethingNew", 1)); err != nil {
		t.Fatalf("outside the tests, an unclassified key is only logged: %v", err)
	}
}
