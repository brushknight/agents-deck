package queue

import (
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/domain/model"
)

func TestDecide(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	timing := Timing{TurnWait: 60 * time.Second, Gone: 600 * time.Second}
	idle := func(since int) Agent {
		return Agent{OnDeck: true, Status: model.Idle, Since: at(since), Trusted: true}
	}
	sent := func(since, when int) Marks { return Marks{Sent: true, SentSince: at(since), SentAt: at(when)} }
	for _, c := range []struct {
		name string
		a    Agent
		m    Marks
		now  int
		want Decision
	}{
		{"idle, nothing in flight", idle(0), Marks{}, 100, Decision{Step: Deliver}},
		{"running", Agent{OnDeck: true, Status: model.Running}, Marks{}, 100, Decision{}},
		{"waiting on a question", Agent{OnDeck: true, Status: model.Waiting}, Marks{}, 100, Decision{}},
		{"starting", Agent{OnDeck: true, Status: model.Starting}, Marks{}, 100, Decision{}},
		{"exited", Agent{OnDeck: true, Status: model.Exited}, Marks{}, 100, Decision{}},
		{"error", Agent{OnDeck: true, Status: model.Error}, Marks{}, 100, Decision{}},
		{"busy with one in flight keeps it", Agent{OnDeck: true, Status: model.Running, Trusted: true}, sent(0, 10), 500, Decision{}},

		{"just went missing", Agent{}, Marks{}, 100, Decision{NoteMissing: true}},
		{"missing a while", Agent{}, Marks{Missing: at(0)}, 599, Decision{}},
		{"missing long enough", Agent{}, Marks{Missing: at(0)}, 600, Decision{Step: Drop}},
		{"gone with zero wait", Agent{}, Marks{}, 0, Decision{NoteMissing: true}},

		{"in flight, no turn yet", idle(0), sent(0, 10), 69, Decision{}},
		{"in flight, no turn by the wait, trusted", idle(0), sent(0, 10), 70, Decision{Step: NotTaken}},
		{"in flight, no turn by the wait, untrusted", Agent{OnDeck: true, Status: model.Idle, Since: at(0)}, sent(0, 10), 70, Decision{Step: Deliver, Taken: true}},
		{"untrusted, before the wait", Agent{OnDeck: true, Status: model.Idle, Since: at(0)}, sent(0, 10), 69, Decision{}},
		{"its turn ran", idle(50), sent(0, 10), 60, Decision{Step: Deliver, Taken: true}},
		{"its turn ran, retry pending", idle(50), Marks{Sent: true, SentSince: at(0), SentAt: at(10), Retry: at(90)}, 60, Decision{Taken: true}},

		{"held from the start, not seen yet", idle(5), Marks{Held: true}, 100, Decision{AdoptHold: true}},
		{"held, status unchanged", idle(5), Marks{Held: true, HeldSince: at(5)}, 9999, Decision{}},
		{"held, status moved", idle(30), Marks{Held: true, HeldSince: at(5)}, 100, Decision{Step: Deliver, Lift: true}},
		{"held, moved, retry pending", idle(30), Marks{Held: true, HeldSince: at(5), Retry: at(200)}, 100, Decision{Lift: true}},
		{"held and busy", Agent{OnDeck: true, Status: model.Running, Since: at(30)}, Marks{Held: true, HeldSince: at(5)}, 100, Decision{}},
		{"taken then held unchanged", idle(50), Marks{Sent: true, SentSince: at(0), SentAt: at(10), Held: true, HeldSince: at(50)}, 60, Decision{Taken: true}},

		{"retry pending", idle(0), Marks{Retry: at(130)}, 129, Decision{}},
		{"retry due", idle(0), Marks{Retry: at(130)}, 130, Decision{Step: Deliver}},
	} {
		if got := Decide(c.a, c.m, at(c.now), timing); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestTrusts(t *testing.T) {
	for _, c := range []struct {
		a    model.Agent
		want bool
	}{
		{model.Agent{Tool: "claude"}, true},
		{model.Agent{Tool: "codex", App: "orca"}, true},
		{model.Agent{Tool: "codex"}, false},
		{model.Agent{Tool: "shell"}, false},
	} {
		if got := Trusts(c.a); got != c.want {
			t.Errorf("%+v: %v", c.a, got)
		}
	}
}
