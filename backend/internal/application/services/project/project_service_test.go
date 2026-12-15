package project

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/controller"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
)

// fakeBook is a project list with harbor on it; it records each change.
type fakeBook struct {
	controller.ProjectBook
	calls []string
}

func (f *fakeBook) CreateProject(p controller.ProjectInfo) (controller.ProjectInfo, error) {
	f.calls = append(f.calls, "create "+p.Name)
	if p.Name == "harbor" {
		return p, errors.New("there is a project called harbor already")
	}
	p.ID = "p3new"
	return p, nil
}

func (f *fakeBook) ChangeProject(project string, c controller.ProjectChange) (controller.ProjectInfo, error) {
	f.calls = append(f.calls, "change "+project)
	if project != "harbor" {
		return controller.ProjectInfo{ID: "junk"}, errors.New("no project called " + project)
	}
	name := project
	if c.Name != nil {
		name = *c.Name
	}
	return controller.ProjectInfo{ID: "p0a1b2c3d", Name: name, Folders: []string{"/work/harbor"}}, nil
}

func (f *fakeBook) RemoveProject(project string) error {
	f.calls = append(f.calls, "remove "+project)
	if project != "harbor" {
		return errors.New("no project called " + project)
	}
	return nil
}

var chief = access.Token("chief", "").Holding(access.Admin, access.Network)

func newProjectBus(book controller.ProjectBook) *bus.Bus {
	b := bus.New(nil, nil, nil)
	Register(b, NewService(func() controller.ProjectBook { return book }))
	return b
}

func ptr(s string) *string { return &s }

func create(b *bus.Bus, c projectcreate.ProjectCreateCommand) (Changed, error) {
	c.Caller = chief
	return bus.Send[projectcreate.ProjectCreateCommand, Changed](context.Background(), b, c)
}

func update(b *bus.Bus, c projectupdate.ProjectUpdateCommand) (Changed, error) {
	c.Caller = chief
	return bus.Send[projectupdate.ProjectUpdateCommand, Changed](context.Background(), b, c)
}

func remove(b *bus.Bus, c projectremove.ProjectRemoveCommand) (Changed, error) {
	c.Caller = chief
	return bus.Send[projectremove.ProjectRemoveCommand, Changed](context.Background(), b, c)
}

// Each project command needs admin, from either side, and waits for no
// agent: it names none.
func TestService_Messages(t *testing.T) {
	b := newProjectBus(&fakeBook{})
	var names []string
	for _, m := range b.Messages() {
		names = append(names, m.Name())
		if m.Need() != access.Admin || m.Surface() != access.Network {
			t.Errorf("%s needs %s on %v", m.Name(), m.Need(), m.Surface())
		}
		if _, aimed := m.(bus.Aimed); aimed {
			t.Errorf("%s names an agent", m.Name())
		}
	}
	if !reflect.DeepEqual(names, []string{"mcp create_project", "mcp remove_project", "mcp update_project"}) {
		t.Errorf("%q", names)
	}
	act := access.Token("doer", "").Holding(access.Act, access.Network)
	if _, err := bus.Send[projectremove.ProjectRemoveCommand, Changed](context.Background(), b, projectremove.ProjectRemoveCommand{Project: "harbor", Caller: act}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Errorf("remove with act: %v", err)
	}
}

// A change the list made or refused writes one line: what was done, to
// which project, 200 or 400. One stopped before the list writes none, and
// the list never hears of it.
func TestService_Lines(t *testing.T) {
	book := &fakeBook{}
	b := newProjectBus(book)
	for _, c := range []struct {
		name string
		run  func() (Changed, error)
		err  string
		line *bus.Line
		info controller.ProjectInfo
	}{
		{"create", func() (Changed, error) {
			return create(b, projectcreate.ProjectCreateCommand{Project: "garden", Folders: []string{"/work/garden"}, Tool: "codex"})
		}, "", &bus.Line{Action: "create project", Status: 200, Detail: "garden"},
			controller.ProjectInfo{ID: "p3new", Name: "garden", Folders: []string{"/work/garden"}, Tool: "codex"}},
		{"create taken", func() (Changed, error) { return create(b, projectcreate.ProjectCreateCommand{Project: "harbor"}) },
			"there is a project called harbor already", &bus.Line{Action: "create project", Status: 400, Detail: "harbor"}, controller.ProjectInfo{}},
		{"create no name", func() (Changed, error) {
			return create(b, projectcreate.ProjectCreateCommand{Folders: []string{"/work/x"}})
		},
			"name is required", nil, controller.ProjectInfo{}},
		{"rename", func() (Changed, error) {
			return update(b, projectupdate.ProjectUpdateCommand{Project: "harbor", NewName: ptr("port")})
		}, "", &bus.Line{Action: "change project", Status: 200, Detail: "harbor"},
			controller.ProjectInfo{ID: "p0a1b2c3d", Name: "port", Folders: []string{"/work/harbor"}}},
		{"change missing", func() (Changed, error) { return update(b, projectupdate.ProjectUpdateCommand{Project: "nowhere"}) },
			"no project called nowhere", &bus.Line{Action: "change project", Status: 400, Detail: "nowhere"}, controller.ProjectInfo{}},
		{"empty name", func() (Changed, error) {
			return update(b, projectupdate.ProjectUpdateCommand{Project: "harbor", NewName: ptr("")})
		}, "name can't be empty: leave it out to keep the name", nil, controller.ProjectInfo{}},
		{"change no project", func() (Changed, error) { return update(b, projectupdate.ProjectUpdateCommand{NewName: ptr("")}) },
			"project is required", nil, controller.ProjectInfo{}},
		{"remove", func() (Changed, error) { return remove(b, projectremove.ProjectRemoveCommand{Project: "harbor"}) },
			"", &bus.Line{Action: "remove project", Status: 200, Detail: "harbor"}, controller.ProjectInfo{}},
		{"remove missing", func() (Changed, error) { return remove(b, projectremove.ProjectRemoveCommand{Project: "nowhere"}) },
			"no project called nowhere", &bus.Line{Action: "remove project", Status: 400, Detail: "nowhere"}, controller.ProjectInfo{}},
		{"remove no project", func() (Changed, error) { return remove(b, projectremove.ProjectRemoveCommand{}) },
			"project is required", nil, controller.ProjectInfo{}},
	} {
		res, err := c.run()
		if c.err == "" && err != nil || c.err != "" && (err == nil || err.Error() != c.err) {
			t.Errorf("%s: %v", c.name, err)
		}
		var want []bus.Line
		if c.line != nil {
			want = []bus.Line{*c.line}
		}
		if !reflect.DeepEqual(res.Lines(), want) {
			t.Errorf("%s: lines %+v", c.name, res.Lines())
		}
		if !reflect.DeepEqual(res.Project, c.info) {
			t.Errorf("%s: %+v", c.name, res.Project)
		}
	}
	want := []string{"create garden", "create harbor", "change harbor", "change nowhere", "remove harbor", "remove nowhere"}
	if !reflect.DeepEqual(book.calls, want) {
		t.Errorf("the list heard %q", book.calls)
	}
}

// With no project list, every command says so first, before its own
// checks, and writes nothing.
func TestService_NoProjects(t *testing.T) {
	b := newProjectBus(nil)
	for _, run := range []func() (Changed, error){
		func() (Changed, error) { return create(b, projectcreate.ProjectCreateCommand{}) },
		func() (Changed, error) { return update(b, projectupdate.ProjectUpdateCommand{NewName: ptr("")}) },
		func() (Changed, error) { return remove(b, projectremove.ProjectRemoveCommand{}) },
	} {
		res, err := run()
		if err == nil || err.Error() != "projects are not available on this service" || !errors.Is(err, apperrors.ErrUnavailable) || len(res.Lines()) != 0 {
			t.Errorf("%v %+v", err, res)
		}
	}
}
