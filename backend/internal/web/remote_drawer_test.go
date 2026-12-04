package web_test

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/brushknight/agents-deck/backend/internal/web"
)

// Another machine's agent in the drawer (both views): Open in terminal is
// off, and the note under it says where its terminal is, the same text as
// the button's tooltip.
func TestRemoteAgentTerminalHint(t *testing.T) {
	b, _ := fs.ReadFile(web.Static(), "settings.js")
	js := string(b)
	if !strings.Contains(js, "const terminalThere = (a) => `Its terminal is on ${machineOf(a)}`;") {
		t.Error(`no terminalThere giving "Its terminal is on <machine>"`)
	}
	if !regexp.MustCompile(`if \(a\.machineTag\) \{\s*acts\.append\(h\('button', \{ type: 'button', class: 'btn sm', disabled: true, title: terminalThere\(a\) \}, openLabel\(a\)\)\);\s*say2\(note, terminalThere\(a\)\);`).MatchString(js) {
		t.Error("the drawer's button for another machine's agent isn't disabled Open in terminal with the hint as tooltip and note")
	}
	if strings.Contains(js, "agentctl attach ${") {
		t.Error("the drawer still gives an agentctl attach line")
	}

	// A call waiting for a machine that is still connecting goes out once
	// it answers; for one that was away, once it is back.
	if !strings.Contains(js, "?.connecting ? 'goes out once it answers' : 'goes out once it is back'") || strings.Count(js, "goesOut(") < 2 ||
		!strings.Contains(js, "out once it ${m.connecting ? 'answers' : 'is back'}") {
		t.Error("the wait wording doesn't tell a connecting machine from one that is away")
	}
}
