//go:build e2e

package e2e

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// Agents on another machine: seen on both, and acted on from either side
// (real shell agents in each deck's own tmux server).

func init() {
	Add(Scenario{Name: "poke-both-ways", Needs: []Feature{Tmux}, Run: scenarioPoke})
	Add(Scenario{Name: "remote-start", Needs: []Feature{Tmux, RemoteStart}, Run: scenarioRemoteStart})
}

// Each deck prompts, answers and interrupts the other's agent; the
// prompt runs there, the calls are in the other's audit log with who
// asked, and agentctl ls lists both machines' agents.
func scenarioPoke(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	Join(t, a, b)
	a.StartShell("left")
	b.StartShell("right")
	for _, p := range []struct {
		from, to *Deck
		title    string
	}{{a, b, "right"}, {b, a, "left"}} {
		r := WaitAgentOn(t, p.from, p.to.Name, p.title)
		marker := "from-" + p.from.Name
		if code, body := p.from.API("POST", "/v1/agents/"+r.ID+"/prompt", map[string]string{"text": "touch " + marker}, nil); code >= 300 {
			t.Fatalf("%s prompts %s: %d %s", p.from.Name, r.ID, code, body)
		}
		WaitFile(t, filepath.Join(p.to.Work, marker), 20e9)
		// A shell has no question open: the answer reaches the other
		// machine, which refuses it (409: not its current prompt).
		if code, body := p.from.API("POST", "/v1/agents/"+r.ID+"/answer", map[string]string{"promptId": "p999", "key": "1"}, nil); code != http.StatusConflict {
			t.Errorf("%s answers %s: %d %s, want the other machine's 409", p.from.Name, r.ID, code, body)
		}
		if code, body := p.from.API("POST", "/v1/agents/"+r.ID+"/interrupt", nil, nil); code != http.StatusNoContent {
			t.Errorf("%s interrupts %s: %d %s", p.from.Name, r.ID, code, body)
		}
		// Each call is a line of the other machine's audit log, naming
		// who asked and the agent's own id there.
		local, _, _ := strings.Cut(r.ID, "@")
		for _, call := range []string{"prompt", "answer", "interrupt"} {
			path := "/v1/agents/" + local + "/" + call
			Eventually(t, 10e9, p.to.Name+"'s audit log has "+p.from.Name+"'s "+call, func() (bool, string) {
				log := p.to.Audit()
				for _, line := range strings.Split(log, "\n") {
					if strings.Contains(line, path) && strings.Contains(line, p.from.Name) {
						return true, ""
					}
				}
				return false, lastLines(log, 8)
			})
		}
		if ls := p.from.MustCLI("ls"); !strings.Contains(ls, p.title) || !strings.Contains(ls, p.to.Name) {
			t.Errorf("%s: agentctl ls:\n%s", p.from.Name, ls)
		}
	}
	// attachRemote is where P11's attach goes: attach from one machine to
	// the other's agent, type, and see it there.
	attachRemote(t, a, b)
}

// attachRemote is a hook for attach between machines (P11); until then it
// does nothing.
var attachRemote = func(t *testing.T, from, to *Deck) {}

// agentctl new --on starts an agent on the other machine, in a folder
// there; it runs there and both decks show it.
func scenarioRemoteStart(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	Join(t, a, b)
	out := a.MustCLI("new", b.Work, "--on", "basement", "-c", "shell", "-t", "sent", "-d")
	if t.Failed() {
		t.Log(out)
	}
	if b.AgentTitled("sent") == nil {
		WaitAgentOn(t, a, "basement", "sent")
	}
	r := WaitAgentOn(t, a, "basement", "sent")
	if code, body := a.API("POST", "/v1/agents/"+r.ID+"/prompt", map[string]string{"text": "touch started-there"}, nil); code >= 300 {
		t.Fatalf("prompt: %d %s", code, body)
	}
	WaitFile(t, filepath.Join(b.Work, "started-there"), 20e9)
	if l := b.AgentTitled("sent"); l == nil {
		t.Errorf("basement doesn't run it as its own: %+v", l)
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
