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

	"github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/agent"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// Apply moves the entry to the event's status, with what SetStatus clears.
func TestApply(t *testing.T) {
	e := &sessions.Entry{A: model.Agent{ID: "k3f9a2", Status: model.Waiting, Waiting: &model.Prompt{ID: "p1"},
		Error: &model.ErrInfo{Message: "overloaded"}, Activity: &model.Activity{Tool: "Edit"}}}
	before := time.Now()
	e.Apply(agent.Working)
	if e.A.Status != model.Running || e.A.Waiting != nil || e.A.Error != nil || e.A.Activity == nil {
		t.Fatalf("working: %+v", e.A)
	}
	if e.A.StatusSince.Before(before) {
		t.Errorf("a real change didn't move statusSince: %v", e.A.StatusSince)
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
// says which event caused it: no SetStatus (called or taken as a value) and
// no status written directly, outside internal/application/store and the entry's own
// methods.
func TestStatusChangesGoThroughApply(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	store := filepath.Join(root, "internal", "application", "store")
	// The entry's own methods (Apply, and the SetStatus it calls) live with
	// the sessions port since I04.
	entry := filepath.Join(root, "internal", "application", "ports", "out", "sessions", "entry.go")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || path == store) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || path == entry {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if n.Sel.Name == "SetStatus" {
					t.Errorf("%s: SetStatus outside the store: use Apply(agent.<event>)", fset.Position(n.Pos()))
				}
			case *ast.AssignStmt:
				for _, l := range n.Lhs {
					if s, ok := l.(*ast.SelectorExpr); ok && s.Sel.Name == "Status" {
						if a, ok := s.X.(*ast.SelectorExpr); ok && a.Sel.Name == "A" {
							t.Errorf("%s: a status written directly: use Apply(agent.<event>)", fset.Position(n.Pos()))
						}
					}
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

// ApplyAt stamps a real change with the time it happened by the reporting
// app's clock (never a time still to come, never before the last stamp); no
// change moves nothing. AddSince keeps the status time it is given; Add
// stamps now.
func TestApplyAtAndAddKeepSince(t *testing.T) {
	then := time.Now().Add(-3 * time.Hour).UTC()
	e := &sessions.Entry{A: model.Agent{ID: "s1nc3a", Status: model.Running, StatusSince: then.Add(-time.Hour)}}
	e.ApplyAt(agent.Done, then)
	if e.A.Status != model.Idle || !e.A.StatusSince.Equal(then) {
		t.Fatalf("done at %v: %s since %v", then, e.A.Status, e.A.StatusSince)
	}
	e.ApplyAt(agent.Done, time.Now())
	if !e.A.StatusSince.Equal(then) {
		t.Errorf("the same status moved statusSince to %v", e.A.StatusSince)
	}
	e.ApplyAt(agent.Working, time.Now().Add(time.Hour))
	if e.A.StatusSince.After(time.Now()) {
		t.Errorf("a time still to come: since %v", e.A.StatusSince)
	}

	s := New(nil, "test", "0")
	s.AddSince(&sessions.Entry{A: model.Agent{ID: "s1nc3b", Status: model.Idle}}, then)
	before := time.Now()
	s.Add(&sessions.Entry{A: model.Agent{ID: "s1nc3c", Status: model.Idle, StatusSince: then}})
	if b, _ := s.Get("s1nc3b"); !b.A.StatusSince.Equal(then) {
		t.Errorf("added with a status time: since %v, want %v", b.A.StatusSince, then)
	}
	if c, _ := s.Get("s1nc3c"); c.A.StatusSince.Before(before.Add(-time.Second)) || c.A.StatusSince.IsZero() {
		t.Errorf("added without one: since %v, want now", c.A.StatusSince)
	}
}
