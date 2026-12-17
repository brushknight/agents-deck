package agent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

// diagramPage is the status machine's page (docs/architecture).
const diagramPage = "../../../../docs/architecture/status-machine.md"

// arrow is one transition line of a Mermaid stateDiagram: from --> to : label.
var arrow = regexp.MustCompile(`^\s*(\S+)\s*-->\s*(\S+)\s*(?::\s*(.*?))?\s*$`)

// TestStatusMachineDiagram holds docs/architecture/status-machine.md to the
// code: its first diagram names every status (domain/model) and every event
// (this package) and no other, and every arrow on the page, in any diagram,
// is what Apply does.
func TestStatusMachineDiagram(t *testing.T) {
	raw, err := os.ReadFile(diagramPage)
	if err != nil {
		t.Fatal(err)
	}
	diagrams := stateDiagrams(string(raw))
	if len(diagrams) == 0 {
		t.Fatal("no stateDiagram-v2 block on the page")
	}

	statuses := constValues(t, "../model/model.go", "Status")
	events := eventNames(t)

	// The first diagram: every status and every event, and nothing else.
	inStates, inEvents := map[string]bool{}, map[string]bool{}
	for _, a := range diagrams[0] {
		for _, s := range []string{a.from, a.to} {
			if s != "any" && s != "[*]" {
				inStates[s] = true
			}
		}
		if a.label != "" {
			inEvents[a.label] = true
		}
	}
	for _, s := range statuses {
		if !inStates[s] {
			t.Errorf("status %q is in domain/model but not in the first diagram of %s", s, diagramPage)
		}
		delete(inStates, s)
	}
	for s := range inStates {
		t.Errorf("the first diagram names status %q, which domain/model doesn't have", s)
	}
	for _, e := range events {
		if !inEvents[e] {
			t.Errorf("event %q is in domain/agent but not in the first diagram of %s", e, diagramPage)
		}
		delete(inEvents, e)
	}
	for e := range inEvents {
		t.Errorf("the first diagram names event %q, which domain/agent doesn't have", e)
	}

	// Every arrow on the page: the event leads where Apply leads.
	byName := map[string]Event{}
	for i := range events {
		byName[Event(i+1).String()] = Event(i + 1)
	}
	for n, d := range diagrams {
		for _, a := range d {
			if a.to == "[*]" {
				continue // the agent is forgotten (agentctl rm, or an exited one cleared)
			}
			ev, ok := byName[a.label]
			if !ok {
				t.Errorf("diagram %d: %s --> %s has no event label (%q)", n+1, a.from, a.to, a.label)
				continue
			}
			from := model.Status(a.from)
			if a.from == "any" || a.from == "[*]" {
				from = ""
			}
			if got := Apply(from, ev); string(got) != a.to {
				t.Errorf("diagram %d: %s --> %s : %s, but Apply gives %q", n+1, a.from, a.to, a.label, got)
			}
		}
	}
}

type transition struct{ from, to, label string }

// stateDiagrams is the arrows of each ```mermaid block that is a
// stateDiagram-v2, in page order.
func stateDiagrams(page string) [][]transition {
	var out [][]transition
	var cur []transition
	in, isState := false, false
	for _, line := range strings.Split(page, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case !in && trim == "```mermaid":
			in, isState, cur = true, false, nil
		case in && trim == "```":
			if isState {
				out = append(out, cur)
			}
			in = false
		case in && trim == "stateDiagram-v2":
			isState = true
		case in && isState:
			if m := arrow.FindStringSubmatch(line); m != nil {
				cur = append(cur, transition{from: m[1], to: m[2], label: strings.TrimSpace(m[3])})
			}
		}
	}
	return out
}

// constValues is the string values of the constants of type typ in file.
func constValues(t *testing.T, file, typ string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, s := range g.Specs {
			v := s.(*ast.ValueSpec)
			if id, ok := v.Type.(*ast.Ident); !ok || id.Name != typ {
				continue
			}
			for _, val := range v.Values {
				if lit, ok := val.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, _ := strconv.Unquote(lit.Value)
					out = append(out, s)
				}
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("no %s constants in %s", typ, file)
	}
	return out
}

// eventNames is the names (String) of the Event constants in status.go, in
// order: the iota block that starts with a constant of type Event. An event
// with no name of its own fails.
func eventNames(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "status.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST || len(g.Specs) == 0 {
			continue
		}
		if id, ok := g.Specs[0].(*ast.ValueSpec).Type.(*ast.Ident); !ok || id.Name != "Event" {
			continue
		}
		for _, s := range g.Specs {
			n += len(s.(*ast.ValueSpec).Names)
		}
	}
	if n == 0 {
		t.Fatal("no Event constants in status.go")
	}
	out := make([]string, n)
	for i := range out {
		ev := Event(i + 1)
		if ev.String() == "unknown" {
			t.Fatalf("event %d has no name in Event.String", i+1)
		}
		if _, ok := statusAfter[ev]; !ok {
			t.Errorf("event %s leads to no status in statusAfter", ev)
		}
		out[i] = ev.String()
	}
	return out
}
