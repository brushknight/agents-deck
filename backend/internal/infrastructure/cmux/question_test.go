package cmux

import (
	"strings"
	"testing"

	sessionport "github.com/brushknight/agents-deck/backend/internal/application/ports/out/sessions"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/redact"
	"github.com/brushknight/agents-deck/backend/internal/infrastructure/claude"
)

const toppings = `
────────────────────────────────────────────────────────────────
←  ☒ Color  ☒ Size  ☒ Toppings  ✔ Submit  →

Which toppings?

❯ 1. [✔] Cheese
  2. [ ] Ham
  3. [✔] Olives
  4. [ ] Type something
     Submit
────────────────────────────────────────────────────────────────`

// ask reports a question to e as cmux's hooks would, each time with a new
// updatedAt, and keeps the agent as the store would (redacted).
type ask struct {
	e *sessionport.Entry
	n float64
}

func newAsk() *ask {
	e := &sessionport.Entry{External: true, SessionID: "s1", Session: sessionport.Cmux("S1")}
	e.A = model.Agent{ID: "c12345", Tool: "claude", App: "cmux", Status: model.Running}
	return &ask{e: e}
}

func (a *ask) report(screen, body string) *model.Prompt {
	a.n++
	Report{Session: Session{ID: "s1", Surface: "S1", Lifecycle: "needsInput", Body: body, Updated: a.n}, Screen: screen}.Apply(a.e)
	redact.Prompt(a.e.A.Waiting) // as the store keeps it
	return a.e.A.Waiting
}

// A pick-any form reported again keeps its form with the question, so
// "next" is still typed as Tab, not as the option's number.
func TestFormReportedAgainKeepsNext(t *testing.T) {
	a := newAsk()
	first := a.report(toppings, "")
	if claude.ScreenFormKey(a.e, "4") != "\t" {
		t.Fatalf("first report: next isn't Tab: %+v", a.e.Form)
	}
	again := a.report(toppings, "")
	if again.ID != first.ID {
		t.Fatalf("the same form got a new id: %s -> %s", first.ID, again.ID)
	}
	if claude.ScreenFormKey(a.e, "4") != "\t" || claude.ActiveForm(a.e) == nil {
		t.Fatalf("reported again: next isn't Tab: form %+v, waiting %s", a.e.Form, a.e.A.Waiting.ID)
	}
}

// Two questions that differ only in a secret look the same as the store
// keeps them (redacted), so they share a prompt id. This pins that: telling
// them apart needs a hash of the text before redaction, its own change.
func TestQuestionsDifferingInASecretShareAnID(t *testing.T) {
	a := newAsk()
	first := a.report("", "Deploy with token=abcdef0123456789?\n[Yes] [No]")
	if got := a.report("", "Deploy with token=abcdef0123456789?\n[Yes] [No]"); got.ID != first.ID {
		t.Fatalf("the same question got a new id: %s -> %s", first.ID, got.ID)
	}
	if got := a.report("", "Deploy with token=zyxwvu9876543210?\n[Yes] [No]"); got.ID != first.ID || strings.Contains(got.Title, "zyxwvu") {
		t.Fatalf("another secret: %+v", got)
	}
}

// A different question is a new question, with a new id.
func TestADifferentQuestionIsNew(t *testing.T) {
	a := newAsk()
	first := a.report("", "Red or blue?\n[Red] [Blue]")
	if got := a.report("", "Green or yellow?\n[Green] [Yellow]"); got.ID == first.ID {
		t.Fatalf("a different question kept the id %s", first.ID)
	}
}

// A question is compared with the held one as the store keeps it: title,
// detail and every option's key and label.
func TestSamePromptComparesAll(t *testing.T) {
	held := &model.Prompt{ID: "p1", Title: "pick one", Detail: "the build is red", Options: []model.Option{{Key: "1", Label: "retry"}, {Key: "2", Label: "skip"}}}
	read := func() *model.Prompt {
		return &model.Prompt{ID: "p2", Title: "pick one", Detail: "the build is red", Options: []model.Option{{Key: "1", Label: "retry"}, {Key: "2", Label: "skip"}}}
	}
	if !samePrompt(read(), held) {
		t.Fatal("the same question")
	}
	for name, change := range map[string]func(*model.Prompt){
		"title":  func(p *model.Prompt) { p.Title = "pick two" },
		"detail": func(p *model.Prompt) { p.Detail = "the build is green" },
		"label":  func(p *model.Prompt) { p.Options[1].Label = "stop" },
		"key":    func(p *model.Prompt) { p.Options[1].Key = "3" },
		"count":  func(p *model.Prompt) { p.Options = p.Options[:1] },
	} {
		p := read()
		change(p)
		if samePrompt(p, held) {
			t.Errorf("another %s: the same question", name)
		}
	}
}

// The hook's note is redacted before it is cut and lower cased.
func TestBodyRedactedBeforeTheCut(t *testing.T) {
	key := "sk-" + "ant-api03-" + "Zq9xW2mPLk7Rt4Vb" + "8Nc1Hd6Fg3Js5Ka0" + "Qw2Ee9Rr7Tt4Yy1U" + "u8Ii6Oo3Pp5Aa0Ss2Dd" // made up
	p := bodyPrompt(&model.Prompt{Title: "needs you"}, strings.Repeat("x ", 90)+key+" done")
	if t2 := redact.String(p.Title); strings.Contains(strings.ToLower(t2), "sk-"+"ant-api03-zq9x") {
		t.Fatalf("the note shows part of the key: %q", t2)
	}
	// A random-looking token is known by its mixed case: lower cased first,
	// it would pass as a word.
	p = bodyPrompt(&model.Prompt{Title: "needs you"}, "Use "+"Zq9xW2mPLk7Rt4Vb"+"8Nc1Hd6Fg3Js5Ka0"+" for it?")
	if t2 := redact.String(p.Title); strings.Contains(t2, "zq9xw2mp") {
		t.Fatalf("the note was lower cased before redaction: %q", t2)
	}
}

// An option whose label holds a secret is the same option as the held one,
// which the store keeps redacted: the question read again keeps its id.
func TestSamePromptRedactsTheLabels(t *testing.T) {
	label := "use token=" + "abcdef" + "0123456789"
	read := func() *model.Prompt {
		return &model.Prompt{ID: "p2", Title: "pick one", Options: []model.Option{{Key: "1", Label: label}, {Key: "2", Label: "skip"}}}
	}
	held := read()
	held.ID = "p1"
	redact.Prompt(held) // as the store keeps it
	if held.Options[0].Label == label {
		t.Fatalf("the label isn't redacted: %q", held.Options[0].Label)
	}
	if !samePrompt(read(), held) {
		t.Error("a label with a secret in it: a new question each time it is read")
	}
}
