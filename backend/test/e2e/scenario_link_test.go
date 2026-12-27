//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The machines' link: joining, taking a machine out, leaving, and a
// machine that is gone for a while (asleep, or crashed) and comes back.

func init() {
	Add(Scenario{Name: "join", Run: scenarioJoin})
	Add(Scenario{Name: "introduce-third", Needs: []Feature{Members}, Run: scenarioIntroduce})
	Add(Scenario{Name: "remove", Run: scenarioRemove})
	Add(Scenario{Name: "leave", Run: scenarioLeave})
	Add(Scenario{Name: "asleep-and-back", Needs: []Feature{Tmux}, Run: scenarioAsleep})
	Add(Scenario{Name: "crash-and-back", Run: scenarioCrash})
	Add(Scenario{Name: "clock-offset", Needs: []Feature{ClockOffset}, Run: func(t *testing.T) {}})
}

// Two decks join over TLS with a one-time code; each lists the other, on
// the API and in agentctl machines; a code works once.
func scenarioJoin(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	code := a.Invite()
	out := b.MustCLI("machines", "join", a.Device, code)
	if !strings.Contains(out, "joined attic") {
		t.Fatalf("join: %s", out)
	}
	WaitReachable(t, a, "basement", true)
	WaitReachable(t, b, "attic", true)
	for _, d := range []*Deck{a, b} {
		list := d.MustCLI("machines")
		other := map[*Deck]string{a: "basement", b: "attic"}[d]
		if !strings.Contains(list, other) || !strings.Contains(list, "this machine") {
			t.Errorf("%s: agentctl machines:\n%s", d.Name, list)
		}
	}
	// The code was used: a third deck can't join with it.
	c := NewDeck(t, "cellar", nil)
	c.Start()
	if out, err := c.CLI("machines", "join", a.Device, code); err == nil {
		t.Errorf("a used code joined again: %s", out)
	}
	sameNames(t, "attic's machines", a.MachineNames(), []string{"basement"})
}

// A third deck joins one member; the other member learns it and trusts
// it without a code of its own.
func scenarioIntroduce(t *testing.T) {
	a, b, c := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil), NewDeck(t, "cellar", nil)
	for _, d := range []*Deck{a, b, c} {
		d.Start()
	}
	Join(t, a, b)
	Join(t, b, c)
	WaitReachable(t, a, "cellar", true)
	WaitReachable(t, c, "attic", true)
	for _, d := range []*Deck{a, b, c} {
		want := map[*Deck][]string{a: {"basement", "cellar"}, b: {"attic", "cellar"}, c: {"attic", "basement"}}[d]
		sameNames(t, d.Name+"'s machines", d.MachineNames(), want)
	}
}

// Removing a machine that can be reached: both forget each other, and the
// removed one can't call in any more.
func scenarioRemove(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	Join(t, a, b)
	out := a.MustCLI("machines", "remove", "--yes", "basement")
	if !strings.Contains(out, "removed basement") {
		t.Fatalf("remove: %s", out)
	}
	Eventually(t, 30e9, "both forget each other", func() (bool, string) {
		return len(a.Machines()) == 0 && len(b.Machines()) == 0, strings.Join(append(a.MachineNames(), b.MachineNames()...), ",")
	})
	if out := b.MustCLI("machines"); !strings.Contains(out, "on its own") {
		t.Errorf("basement after remove:\n%s", out)
	}
	// Joining again needs a new code, and works.
	Join(t, a, b)
}

// Leaving: the machine takes itself out, and the other forgets it.
func scenarioLeave(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	Join(t, a, b)
	out := b.MustCLI("machines", "leave", "--yes")
	if !strings.Contains(out, "left the workspace") || !strings.Contains(out, "attic") {
		t.Fatalf("leave: %s", out)
	}
	Eventually(t, 30e9, "attic forgets basement", func() (bool, string) {
		return len(a.Machines()) == 0, strings.Join(a.MachineNames(), ",")
	})
	if len(b.Machines()) != 0 {
		t.Errorf("basement still lists %v", b.MachineNames())
	}
}

// A machine goes to sleep (its process stopped, its agents still
// running): the other sees it out of reach; a call that only makes sense
// now is refused, a queued prompt waits in the outbox, the local agents
// carry on; when it wakes, the queued prompt goes in, in order, once.
func scenarioAsleep(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	Join(t, a, b)
	b.StartShell("worker")
	local := a.StartShell("local")
	remote := WaitAgentOn(t, a, "basement", "worker")

	b.Pause()
	WaitReachable(t, a, "basement", false)
	if r := WaitAgentOn(t, a, "basement", "worker"); r.Reachable {
		t.Errorf("basement's agent still reachable while basement sleeps: %+v", r)
	}
	// Now: refused, with the machine named.
	code, body := a.API("POST", "/v1/agents/"+remote.ID+"/prompt", map[string]string{"text": "touch now-marker"}, nil)
	if code != http.StatusServiceUnavailable || !strings.Contains(string(body), "basement is out of reach") {
		t.Errorf("prompt now while away: %d %s", code, body)
	}
	if code, body := a.API("POST", "/v1/agents/"+remote.ID+"/interrupt", nil, nil); code != http.StatusServiceUnavailable {
		t.Errorf("interrupt while away: %d %s", code, body)
	}
	// Queued: waits, in order.
	for _, f := range []string{"q1", "q2"} {
		var r struct {
			Waiting  string
			Position int
		}
		code, body := a.API("POST", "/v1/agents/"+remote.ID+"/prompt", map[string]string{"text": "echo " + f + " >> queued", "mode": "queue"}, &r)
		if code != http.StatusAccepted || r.Waiting != "basement" {
			t.Fatalf("queue while away: %d %s", code, body)
		}
	}
	if out := a.MustCLI("machines", "waiting"); strings.Count(out, "waits for basement") != 2 {
		t.Errorf("agentctl machines waiting:\n%s", out)
	}
	// attic's own agent is untouched.
	if code, body := a.API("POST", "/v1/agents/"+local+"/prompt", map[string]string{"text": "touch local-marker"}, nil); code >= 300 {
		t.Errorf("local prompt while basement sleeps: %d %s", code, body)
	}
	WaitFile(t, a.Work+"/local-marker", 20e9)

	b.Resume()
	WaitReachable(t, a, "basement", true)
	// They reach basement in order, once: the first goes in (a shell is
	// idle), the second waits in basement's own queue for the turn to end
	// (a shell never says it ended).
	worker := b.AgentTitled("worker")
	Eventually(t, 60e9, "the queued prompts reached basement, in order, once", func() (bool, string) {
		var q struct{ Queue []struct{ Text string } }
		b.API("GET", "/v1/agents/"+worker.ID+"/queue", nil, &q)
		got := readFile(b.Work + "/queued")
		return got == "q1\n" && len(q.Queue) == 1 && q.Queue[0].Text == "echo q2 >> queued", fmt.Sprintf("ran %q, queued %+v", got, q.Queue)
	})
	Eventually(t, 30e9, "the outbox is empty", func() (bool, string) {
		return a.Machines()["basement"].Waiting == 0, ""
	})
	if _, err := statFile(b.Work + "/now-marker"); err == nil {
		t.Error("the refused prompt ran")
	}
}

// A machine crashes (killed) and starts again: the other sees it go and
// come back, and its agents are shown again.
func scenarioCrash(t *testing.T) {
	a, b := NewDeck(t, "attic", nil), NewDeck(t, "basement", nil)
	a.Start()
	b.Start()
	Join(t, a, b)
	if has(t, Tmux) {
		b.StartShell("worker")
		WaitAgentOn(t, a, "basement", "worker")
		// The deck writes agents.json half a second after a change: an
		// agent started just before a crash isn't kept.
		Eventually(t, 10e9, "basement keeps worker on disk", func() (bool, string) {
			return strings.Contains(readFile(b.Dir+"/agents.json"), `"worker"`), ""
		})
	}
	b.Kill()
	WaitReachable(t, a, "basement", false)
	b.Start()
	WaitReachable(t, a, "basement", true)
	WaitReachable(t, b, "attic", true)
	if has(t, Tmux) {
		Eventually(t, 30e9, "basement's agent is back on attic", func() (bool, string) {
			r := WaitAgentOn(t, a, "basement", "worker")
			return r.Reachable, r.Status
		})
	}
}
