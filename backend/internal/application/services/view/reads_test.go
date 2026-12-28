package view

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/viewpass"
)

func TestReadNeedsAViewAndAName(t *testing.T) {
	d := withPassword(t)
	asked := []string{}
	d.Reader = func(_ context.Context, what string) ([]byte, error) {
		asked = append(asked, what)
		switch what {
		case "mcp":
			return []byte(`{"url":"http://127.0.0.1:7340/mcp","tokens":[{"name":"lead","hash":"abc123","scope":"act"}]}`), nil
		case "system":
			return []byte(`{"version":"0.9.0","configProblem":"/Users/ada/x/config.json is broken"}`), nil
		case "update":
			return nil, errors.New("this service has no updater")
		case "ports":
			return []byte(`not json`), nil
		}
		return []byte(`{}`), nil
	}
	d.Home = "/Users/ada"
	ctx := context.Background()

	// No view, no read: nothing is asked of the reader.
	if _, err := d.Read(ctx, studio, "no-such-token", "state"); ended(err) != "" {
		t.Fatalf("a read without a view: %v", err)
	}
	o, err := d.try(t, studio, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Read(ctx, Viewer{Name: "attic", CA: "cc", Serial: "3"}, o.Token, "state"); err == nil {
		t.Fatal("another machine reads with studio's token")
	}
	if len(asked) != 0 {
		t.Fatalf("the reader was asked without a view: %v", asked)
	}
	d.audit.take()

	// Only the names a view can read, and never a path.
	for _, what := range []string{"diagnostics", "audit", "/admin/v1/settings", "../state", "", "settings/../diagnostics"} {
		if _, err := d.Read(ctx, studio, o.Token, what); err != ErrNoRead {
			t.Errorf("read %q: %v", what, err)
		}
	}
	if len(asked) != 0 || len(d.audit.take()) != 0 {
		t.Fatalf("a refused name reached the reader or the audit log: %v", asked)
	}

	// The answer is cut to its shape, and the home folder is written "~".
	got, err := d.Read(ctx, studio, o.Token, "mcp")
	if err != nil || string(got) != `{"tokens":[{"name":"lead","scope":"act"}]}` {
		t.Fatalf("mcp: %s %v", got, err)
	}
	got, err = d.Read(ctx, studio, o.Token, "system")
	if err != nil || string(got) != `{"configProblem":"~/x/config.json is broken","version":"0.9.0"}` {
		t.Fatalf("system: %s %v", got, err)
	}
	// The first read of a name is in the audit log, the next ones are not.
	if _, err := d.Read(ctx, studio, o.Token, "mcp"); err != nil {
		t.Fatal(err)
	}
	lines := d.audit.take()
	if len(lines) != 2 || lines[0].Action != "view-read mcp" || lines[1].Action != "view-read system" ||
		lines[0].Device != "studio" || lines[0].Detail != "asked by web@studio" {
		t.Fatalf("audit: %+v", lines)
	}
	// A read this machine can't answer.
	var un *UnreadError
	if _, err := d.Read(ctx, studio, o.Token, "update"); !errors.As(err, &un) || un.What != "update" {
		t.Fatalf("a read that fails: %v", err)
	}
	if _, err := d.Read(ctx, studio, o.Token, "ports"); !errors.As(err, &un) {
		t.Fatalf("an answer that isn't JSON: %v", err)
	}
	// Every name a view can read reaches the reader.
	asked = nil
	for _, what := range viewpass.Reads() {
		_, _ = d.Read(ctx, studio, o.Token, what)
	}
	if strings.Join(asked, " ") != strings.Join(viewpass.Reads(), " ") {
		t.Errorf("asked %v", asked)
	}
	// Without a reader nothing is read.
	d.Reader = nil
	if _, err := d.Read(ctx, studio, o.Token, "state"); err != ErrNoRead {
		t.Fatalf("without a reader: %v", err)
	}
	// And a view that ended reads nothing.
	d.Close(studio, o.Token)
	if why := ended(func() error { _, err := d.Read(ctx, studio, o.Token, "state"); return err }()); why != viewpass.EndedLeft {
		t.Fatalf("a read after leaving: %q", why)
	}
}

// A view is read-only by what this package can reach: it imports no
// command, and it never sends on the bus.
func TestTheViewServiceImportsNoCommand(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 3 {
		t.Fatalf("found %v: %v", files, err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, "/ports/in/commands") || strings.HasSuffix(p, "/application/bus") {
				t.Errorf("%s imports %s", f, p)
			}
		}
	}
}
