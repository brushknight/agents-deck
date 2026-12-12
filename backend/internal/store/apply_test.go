package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/model"
)

// Apply moves the entry to the event's status, with what SetStatus clears.
func TestApply(t *testing.T) {
	e := &Entry{A: model.Agent{ID: "k3f9a2", Status: model.Waiting, Waiting: &model.Prompt{ID: "p1"},
		Error: &model.ErrInfo{Message: "overloaded"}, Activity: &model.Activity{Tool: "Edit"}}}
	e.Apply(agent.Working)
	if e.A.Status != model.Running || e.A.Waiting != nil || e.A.Error != nil || e.A.Activity == nil {
		t.Fatalf("working: %+v", e.A)
	}
	since := e.A.StatusSince
	time.Sleep(2 * time.Millisecond)
	e.Apply(agent.Working)
	if !e.A.StatusSince.Equal(since) {
		t.Error("the same status again moved statusSince")
	}
	e.Apply(agent.Done)
	if e.A.Status != model.Idle || e.A.Activity != nil {
		t.Errorf("done: %+v", e.A)
	}
}

// Outside tests, a status changes only through Entry.Apply, so every change
// says which event caused it.
func TestStatusChangesGoThroughApply(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "SetStatus" && filepath.Base(filepath.Dir(path)) != "store" {
					t.Errorf("%s: SetStatus outside the store: use Apply(agent.<event>)", fset.Position(c.Pos()))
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
