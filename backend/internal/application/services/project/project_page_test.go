package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/apperrors"
	"github.com/brushknight/agents-deck/backend/internal/application/bus"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentprompt"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/agentstart"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectcreate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectremove"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/projectupdate"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/commands/queuecancel"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectget"
	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/projectlist"
	queuesvc "github.com/brushknight/agents-deck/backend/internal/application/services/queue"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/project"
	"github.com/brushknight/agents-deck/backend/internal/domain/prompt"
)

var here = access.Caller{Kind: access.KindLocal}.Holding(access.Admin, access.Local)

func newPageBus(book *Book) *bus.Bus {
	b, _ := newPageBuses(book, "")
	return b
}

// sentPrompts are the prompts the page sent on the agent commands' bus:
// got typed in or queued, kept only held while the agent starts (Keep),
// back the kept ones taken back out of the queue.
type sentPrompts struct {
	mu   sync.Mutex
	got  []agentprompt.AgentPromptCommand
	kept []agentprompt.AgentPromptCommand
	back []string
}

func (s *sentPrompts) keeps() ([]agentprompt.AgentPromptCommand, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agentprompt.AgentPromptCommand(nil), s.kept...), append([]string(nil), s.back...)
}

func (s *sentPrompts) list() []agentprompt.AgentPromptCommand {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agentprompt.AgentPromptCommand(nil), s.got...)
}

// newPageBuses is the page's bus, and what reaches the agent commands'
// bus, whose queue keeps every prompt under queued ("": types it in now).
func newPageBuses(book *Book, queued string) (*bus.Bus, *sentPrompts) {
	sp := &sentPrompts{}
	prompts := bus.New(nil, nil, nil)
	bus.Register(prompts, func(_ context.Context, c agentprompt.AgentPromptCommand) (queuesvc.Sent, error) {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if c.Keep {
			sp.kept = append(sp.kept, c)
			id := queued
			if id == "" {
				id = "qkept1"
			}
			return queuesvc.Sent{Queued: true, ID: id, Position: 1}, nil
		}
		sp.got = append(sp.got, c)
		if queued != "" {
			return queuesvc.Sent{Queued: true, ID: queued, Position: 1}, nil
		}
		return queuesvc.Sent{Now: true}, nil
	})
	bus.Register(prompts, func(_ context.Context, c queuecancel.QueueCancelCommand) (struct{}, error) {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		sp.back = append(sp.back, c.QueueID)
		return struct{}{}, nil
	})
	b := bus.New(nil, nil, nil)
	RegisterPage(b, book, func() *bus.Bus { return prompts })
	return b, sp
}

// refusedWith is a refusal's status and reason ("" and 0: none).
func refusedWith(err error) (int, string) {
	var no *apperrors.Refusal
	if errors.As(err, &no) {
		return no.Status, no.Reason
	}
	return 0, ""
}

// Every page call needs admin and works on this computer only: from the
// network, even with admin, the bus refuses it before it reads the body
// or touches the list.
func TestPageMessagesLocalOnly(t *testing.T) {
	book, repo, _ := newTestBook()
	b := newPageBus(book)
	msgs := b.Messages()
	if len(msgs) != 6 {
		t.Fatalf("%d messages", len(msgs))
	}
	for _, m := range msgs {
		if m.Need() != access.Admin || m.Surface() != access.Local {
			t.Errorf("%s: needs %s on %s", m.Name(), m.Need(), m.Surface())
		}
	}
	ctx := context.Background()
	body := &countingReader{r: strings.NewReader(`{"name":"quay","folders":["` + quay + `"]}`)}
	for _, by := range []access.Caller{
		access.Token("chief", "").Holding(access.Admin, access.Network),
		access.Caller{Kind: access.KindLocal}.Holding(access.Act, access.Local),
	} {
		var errs []error
		_, err := bus.Send[projectcreate.ProjectCreatePageCommand, project.Project](ctx, b, projectcreate.ProjectCreatePageCommand{Body: body, Caller: by})
		errs = append(errs, err)
		_, err = bus.Send[projectupdate.ProjectUpdatePageCommand, project.Project](ctx, b, projectupdate.ProjectUpdatePageCommand{Project: "harbor", Body: body, Caller: by})
		errs = append(errs, err)
		_, err = bus.Send[projectremove.ProjectRemovePageCommand, struct{}](ctx, b, projectremove.ProjectRemovePageCommand{Project: "harbor", Caller: by})
		errs = append(errs, err)
		_, err = bus.Send[agentstart.ProjectStartPageCommand, Started](ctx, b, agentstart.ProjectStartPageCommand{Project: "harbor", Body: body, Caller: by})
		errs = append(errs, err)
		_, err = bus.Ask[projectlist.ProjectListQuery, Listed](ctx, b, projectlist.ProjectListQuery{Caller: by})
		errs = append(errs, err)
		_, err = bus.Ask[projectget.ProjectGetQuery, project.Project](ctx, b, projectget.ProjectGetQuery{Project: "harbor", Caller: by})
		errs = append(errs, err)
		for i, err := range errs {
			if !errors.Is(err, apperrors.ErrLocalOnly) && !errors.Is(err, apperrors.ErrForbidden) {
				t.Errorf("%s, call %d: %v", by, i, err)
			}
		}
	}
	if body.n != 0 || repo.writes != 0 {
		t.Errorf("a refused call read %d bytes, wrote %d times", body.n, repo.writes)
	}
}

type countingReader struct {
	r *strings.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// The list as the page reads it, byte for byte, and one project by name or
// id.
func TestPageList(t *testing.T) {
	book, _, st := newTestBook()
	b := newPageBus(book)
	ask := func() string {
		l, err := bus.Ask[projectlist.ProjectListQuery, Listed](context.Background(), b, projectlist.ProjectListQuery{Caller: here})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(l)
		return string(out)
	}
	if got := ask(); got != `{"canStart":false,"projects":[],"tools":["claude","codex","shell"]}` {
		t.Errorf("empty: %s", got)
	}
	p, _ := book.Add(project.Project{Name: "harbor", Folders: []string{"~/notes"}, Hat: &project.Hat{Shape: "cap", Color: "blue"}})
	book.starter = func() Starter { return st }
	want := `{"canStart":true,"projects":[{"id":"` + p.ID + `","name":"harbor","folders":["~/notes"],"folder":"~/notes",` +
		`"hat":{"shape":"cap","color":"blue"},"path":"/home/sam/notes","paths":["/home/sam/notes"]}],"tools":["claude","codex","shell"]}`
	if got := ask(); got != want {
		t.Errorf("list:\n%s\nwant:\n%s", got, want)
	}
	for _, name := range []string{"HARBOR", p.ID} {
		got, err := bus.Ask[projectget.ProjectGetQuery, project.Project](context.Background(), b, projectget.ProjectGetQuery{Project: name, Caller: here})
		if err != nil || got.ID != p.ID || got.Path != "/home/sam/notes" {
			t.Errorf("get %s: %+v %v", name, got, err)
		}
	}
	_, err := bus.Ask[projectget.ProjectGetQuery, project.Project](context.Background(), b, projectget.ProjectGetQuery{Project: "nope", Caller: here})
	if code, msg := refusedWith(err); code != 404 || msg != "no project called nope" {
		t.Errorf("get nope: %v", err)
	}
}

func pageCreate(b *bus.Bus, body string) (project.Project, error) {
	return bus.Send[projectcreate.ProjectCreatePageCommand, project.Project](context.Background(), b,
		projectcreate.ProjectCreatePageCommand{Body: strings.NewReader(body), Caller: here})
}

func pageUpdate(b *bus.Bus, name, body string) (project.Project, error) {
	return bus.Send[projectupdate.ProjectUpdatePageCommand, project.Project](context.Background(), b,
		projectupdate.ProjectUpdatePageCommand{Project: name, Body: strings.NewReader(body), Caller: here})
}

func pageStart(b *bus.Bus, name, body string) (Started, error) {
	return bus.Send[agentstart.ProjectStartPageCommand, Started](context.Background(), b,
		agentstart.ProjectStartPageCommand{Project: name, Body: strings.NewReader(body), Caller: here})
}

// The page's changes: a refusal of the rules carries the status the API
// answers with (apperrors.Refusal), a body is read up to its limit, and an
// update saves the whole project in place of the old one.
func TestPageChanges(t *testing.T) {
	book, repo, _ := newTestBook()
	b := newPageBus(book)
	p, err := pageCreate(b, `{"name":"harbor","folder":"`+app+`","tool":"codex","hat":{"shape":"beret","color":"teal"}}`)
	if err != nil || p.Name != "harbor" || p.Path != app || p.Hat == nil {
		t.Fatalf("create: %+v %v", p, err)
	}
	for _, c := range []struct {
		body string
		code int
		msg  string
	}{
		{`{"name":"HARBOR","folder":"` + web + `"}`, 409, "there is a project called HARBOR already"},
		{`{"name":"x","folder":"` + web + `","hat":{"shape":"fez"}}`, 400, `unknown hat "fez"`},
		{`{"name":`, 400, "the body is not valid JSON"},
		{``, 400, "give the project a name"},
		{`{"name":"x","folders":["` + quay + `"],"tool":"` + strings.Repeat("y", 4096) + `"}`, 400, "the body is not valid JSON"},
	} {
		_, err := pageCreate(b, c.body)
		if code, msg := refusedWith(err); code != c.code || !strings.HasPrefix(msg, c.msg) {
			t.Errorf("%.60s: %v (%d), want %d %q", c.body, err, code, c.code, c.msg)
		}
	}
	// 4096 bytes is read whole.
	pad := 4096 - len(`{"name":"quay","folders":["`+quay+`"],"x":""}`)
	if q, err := pageCreate(b, `{"name":"quay","folders":["`+quay+`"],"x":"`+strings.Repeat(" ", pad)+`"}`); err != nil || q.Name != "quay" {
		t.Errorf("4096 bytes: %+v %v", q, err)
	}

	// An update is the whole project: what it leaves out goes (here the
	// tool and the hat); the id stays.
	u, err := pageUpdate(b, "Harbor", `{"name":"shop","folder":"`+app+`","id":"pforged00"}`)
	if err != nil || u.Name != "shop" || u.ID != p.ID || u.Tool != "" || u.Hat != nil {
		t.Fatalf("update: %+v %v", u, err)
	}
	if got := repo.List()[0]; got.Tool != "" || got.Hat != nil || got.ID != p.ID {
		t.Errorf("kept: %+v", got)
	}
	for _, c := range []struct {
		name, body string
		code       int
	}{
		{"harbor", `{"name":"x","folder":"` + app + `"}`, 404},
		{"shop", `{"name":"quay","folder":"` + app + `"}`, 409},
		{"shop", `[`, 400},
		{"shop", ``, 400},
	} {
		if _, err := pageUpdate(b, c.name, c.body); func() int { code, _ := refusedWith(err); return code }() != c.code {
			t.Errorf("update %s %s: %v, want %d", c.name, c.body, err, c.code)
		}
	}

	_, err = bus.Send[projectremove.ProjectRemovePageCommand, struct{}](context.Background(), b, projectremove.ProjectRemovePageCommand{Project: "quay", Caller: here})
	if err != nil || len(repo.List()) != 1 {
		t.Errorf("remove: %v %+v", err, repo.List())
	}
	_, err = bus.Send[projectremove.ProjectRemovePageCommand, struct{}](context.Background(), b, projectremove.ProjectRemovePageCommand{Project: "quay", Caller: here})
	if code, msg := refusedWith(err); code != 404 || msg != "no project called quay" {
		t.Errorf("remove twice: %v", err)
	}

	// A write that fails is not a refusal: it reads as it is (a 500).
	repo.fail = errors.New("disk full")
	if _, err := pageCreate(b, `{"name":"quay","folder":"`+quay+`"}`); err == nil || err.Error() != "disk full" {
		t.Errorf("a write that failed: %v", err)
	} else if code, _ := refusedWith(err); code != 0 {
		t.Errorf("a write that failed is a refusal: %d", code)
	}
}

// A start from Home: refused in the API's words, its body read up to 16
// KB, and the first prompt typed in after the answer, once the agent is
// ready; none when there is no prompt.
func TestPageStart(t *testing.T) {
	book, _, st := newTestBook()
	b, sent := newPageBuses(book, "")
	book.Add(project.Project{Name: "harbor", Folders: []string{app, web}})
	if _, err := pageStart(b, "harbor", `{"prompt":"hi"}`); func() int { c, _ := refusedWith(err); return c }() != 503 {
		t.Errorf("no starter: %v", err)
	}
	book.starter = func() Starter { return st }
	for _, c := range []struct {
		name, body string
		code       int
		msg        string
	}{
		{"nope", ``, 404, "no project called nope"},
		{"harbor", `{"tool":"vim"}`, 400, "tool must be one of claude, codex, shell"},
		{"harbor", `{"prompt":`, 400, "the body is not valid JSON"},
		{"harbor", `{"prompt":"` + strings.Repeat("x", 16<<10) + `"}`, 400, "the body is not valid JSON"},
	} {
		_, err := pageStart(b, c.name, c.body)
		if code, msg := refusedWith(err); code != c.code || msg != c.msg {
			t.Errorf("%s %.40s: %v, want %d %q", c.name, c.body, err, c.code, c.msg)
		}
	}
	// A body of 16 KB is read whole: the prompt in it is checked (too long).
	pad := 16<<10 - len(`{"prompt":"x","title":""}`)
	if _, err := pageStart(b, "harbor", `{"prompt":"x","title":"`+strings.Repeat(" ", pad)+`"}`); err != nil {
		t.Errorf("16 KB: %v", err)
	}
	s, err := pageStart(b, "harbor", `{"prompt":"fix the tests","folder":"`+web+`"}`)
	if err != nil || s.ID != "a2" || s.Folder != web || s.Prompt != "fix the tests" {
		t.Fatalf("start: %+v %v", s, err)
	}
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && len(sent.list()) < 2; time.Sleep(10 * time.Millisecond) {
	}
	if _, err := pageStart(b, "harbor", ``); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	// Each first prompt goes in once, as the caller's, typed in now.
	got := map[string]agentprompt.AgentPromptCommand{}
	for _, c := range sent.list() {
		got[c.AgentID] = c
	}
	if len(sent.list()) != 2 || !reflect.DeepEqual(got, map[string]agentprompt.AgentPromptCommand{
		"a1": {AgentID: "a1", Text: "x", Mode: prompt.Now, Caller: here},
		"a2": {AgentID: "a2", Text: "fix the tests", Mode: prompt.Now, Caller: here}}) {
		t.Errorf("prompted: %+v", sent.list())
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.created) != 3 || !bytes.Equal([]byte(st.created[1].Dir), []byte(web)) {
		t.Errorf("created: %+v", st.created)
	}
}

// Tags: an update with tags sets them, tidied; one from a page that
// doesn't send tags keeps them.
func TestPageTags(t *testing.T) {
	book, _, _ := newTestBook()
	b := newPageBus(book)
	if _, err := pageCreate(b, `{"name":"harbor","folder":"`+app+`","tags":["iOS"," web "]}`); err != nil {
		t.Fatal(err)
	}
	u, err := pageUpdate(b, "harbor", `{"name":"harbor","folder":"`+app+`"}`)
	if err != nil || !slices.Equal(u.Tags, []string{"ios", "web"}) {
		t.Fatalf("update without tags: %+v %v", u.Tags, err)
	}
	u, err = pageUpdate(b, "harbor", `{"name":"harbor","folder":"`+app+`","tags":[]}`)
	if err != nil || len(u.Tags) != 0 {
		t.Fatalf("update with no tags: %+v %v", u.Tags, err)
	}
	if _, err := pageUpdate(b, "harbor", `{"name":"harbor","folder":"`+app+`","tags":["a b"]}`); err == nil {
		t.Fatal("a bad tag passed")
	}
}
