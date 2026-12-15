package link

import "testing"

// ranks: boss1 70, lead1 50, dev1 30, dev2 30, new1 0.
var ranks = map[string]int{"boss1": 70, "lead1": 50, "dev1": 30, "dev2": 30, "new1": 0}

func TestMayLink(t *testing.T) {
	for _, c := range []struct {
		agent, a, b string
		ok          bool
	}{
		{"lead1", "lead1", "boss1", true}, // one end: anyone
		{"dev1", "boss1", "dev1", true},   // one end, the other way round
		{"lead1", "dev1", "dev2", true},   // both below
		{"lead1", "dev1", "new1", true},
		{"lead1", "dev1", "boss1", false}, // one end above
		{"dev1", "dev2", "new1", false},   // an equal rank isn't below
		{"lead1", "dev1", "lead1x", true}, // an agent not on the deck ranks 0
		{"new1", "dev1", "gone1", false},  // ... which is not below a 0
	} {
		err := MayLink(c.agent, ranks, c.a, c.b)
		if (err == nil) != c.ok {
			t.Errorf("%s links %s-%s: %v, want ok=%v", c.agent, c.a, c.b, err, c.ok)
		}
	}
	want := "boss1 ranks 70, not below lead1 (50): an agent changes the links of agents ranked below it, and its own"
	if err := MayLink("lead1", ranks, "dev1", "boss1"); err == nil || err.Error() != want {
		t.Errorf("why: %v", err)
	}
}

func TestMayRank(t *testing.T) {
	for _, c := range []struct {
		agent, id string
		n         int
		why       string // "" = allowed
	}{
		{"lead1", "lead1", 50, ""}, // its own, unchanged
		{"lead1", "lead1", 10, ""}, // lowered
		{"lead1", "lead1", 0, ""},
		{"lead1", "lead1", 51, "an agent may lower its own rank (50), not raise it"},
		{"lead1", "dev1", 49, ""}, // below it, stays below it
		{"lead1", "dev1", 0, ""},
		{"lead1", "dev1", 50, "an agent ranks others below itself (50), not 50"},
		{"lead1", "dev1", 90, "an agent ranks others below itself (50), not 90"},
		{"lead1", "boss1", 10, "boss1 ranks 70, not below lead1 (50): an agent changes the ranks of agents ranked below it"},
		{"dev1", "dev2", 10, "dev2 ranks 30, not below dev1 (30): an agent changes the ranks of agents ranked below it"},
	} {
		err := MayRank(c.agent, ranks, c.id, c.n)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.why {
			t.Errorf("%s ranks %s %d: %q, want %q", c.agent, c.id, c.n, got, c.why)
		}
	}
}

func TestMayProject(t *testing.T) {
	for _, c := range []struct {
		agent, id string
		why       string
	}{
		{"new1", "new1", ""}, // itself, at any rank
		{"lead1", "dev1", ""},
		{"lead1", "boss1", "boss1 ranks 70, not below lead1 (50): an agent sets the project of agents ranked below it, and its own"},
		{"dev1", "dev2", "dev2 ranks 30, not below dev1 (30): an agent sets the project of agents ranked below it, and its own"},
	} {
		err := MayProject(c.agent, ranks, c.id)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.why {
			t.Errorf("%s sets %s's project: %q, want %q", c.agent, c.id, got, c.why)
		}
	}
}
