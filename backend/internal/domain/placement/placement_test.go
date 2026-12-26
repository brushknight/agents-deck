package placement

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validTag(t string) bool { return t != "" && !strings.ContainsAny(t, " /") }

func ms() []Machine {
	return []Machine{
		{Name: "studio", Self: true, Reachable: true, Folder: false, Agents: 1},
		{Name: "attic", Reachable: true, Folder: true, Agents: 3},
		{Name: "cellar", Reachable: true, Folder: true, Agents: 1},
		{Name: "loft", Reachable: true, Folder: false, Agents: 0},
	}
}

func TestChooseOrder(t *testing.T) {
	cases := []struct {
		name  string
		tags  []string
		rules Rules
		edit  func([]Machine)
		want  string
		why   string
	}{
		{"fewest agents", nil, Rules{}, nil, "cellar", "cellar has a folder of shop and the fewest agents running (1)"},
		{"ties by name", nil, Rules{}, func(m []Machine) { m[1].Agents = 1 }, "attic", "fewest agents running (1)"},
		{"here first", nil, Rules{}, func(m []Machine) { m[0].Folder = true }, "studio", "shop has a folder on this machine"},
		{"default before here", nil, Rules{Default: "attic"}, func(m []Machine) { m[0].Folder = true }, "attic", "the workspace's new agents start on attic"},
		{"tag before default", []string{"web", "ios"}, Rules{Default: "attic", Tags: map[string]string{"ios": "cellar"}}, nil, "cellar", "tag ios of shop goes to cellar"},
		{"first tag wins", []string{"web", "ios"}, Rules{Tags: map[string]string{"ios": "cellar", "web": "attic"}}, nil, "attic", "tag web of shop goes to attic"},
		{"a rule for a machine with no folder doesn't apply", nil, Rules{Default: "loft"}, nil, "cellar", "fewest agents"},
		{"a rule for no such machine doesn't apply", nil, Rules{Default: "nowhere"}, nil, "cellar", "fewest agents"},
		{"default here", nil, Rules{Default: "studio"}, func(m []Machine) { m[0].Folder = true }, "studio", "start on studio"},
		{"away default is passed over, and said", nil, Rules{Default: "attic"}, func(m []Machine) {
			m[1].Reachable = false
			m[1].AwaySince = time.Date(2026, 12, 26, 14, 2, 0, 0, time.Local)
		}, "cellar", "attic (the workspace's default) is out of reach since 14:02, so: cellar has a folder of shop"},
		{"only folder", nil, Rules{}, func(m []Machine) { m[2].Folder = false }, "attic", "attic has the only folder of shop"},
	}
	for _, c := range cases {
		m := ms()
		if c.edit != nil {
			c.edit(m)
		}
		got, err := Choose("shop", c.tags, c.rules, m)
		if err != nil || got.Machine != c.want || !strings.Contains(got.Why, c.why) {
			t.Errorf("%s: %+v %v, want %s (%q)", c.name, got, err, c.want, c.why)
		}
	}
}

func TestChooseRefusedWhenAllAway(t *testing.T) {
	m := ms()
	m[1].Reachable, m[2].Reachable = false, false
	_, err := Choose("shop", nil, Rules{}, m)
	var r *Refused
	if !errors.As(err, &r) || strings.Join(r.Away, ",") != "attic,cellar" {
		t.Fatalf("%v", err)
	}
	// No folder anywhere: here, and the start here says so.
	m = ms()
	m[1].Folder, m[2].Folder = false, false
	if c, err := Choose("shop", nil, Rules{}, m); err != nil || c.Machine != "" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestCleanKeepsOnlyNames(t *testing.T) {
	r := Rules{Default: "../etc", Tags: map[string]string{"ios": "laptop", "bad tag": "attic", "web": "a b", "x": "attic"}}
	c := r.Clean(validTag)
	if c.Default != "" || len(c.Tags) != 2 || c.Tags["ios"] != "laptop" || c.Tags["x"] != "attic" {
		t.Fatalf("%+v", c)
	}
	many := Rules{Tags: map[string]string{}}
	for i := range MaxTags + 10 {
		many.Tags[string(rune('a'+i%26))+strings.Repeat("z", i/26+1)] = "attic"
	}
	if n := len(many.Clean(validTag).Tags); n != MaxTags {
		t.Fatalf("%d", n)
	}
	for _, s := range []string{"", strings.Repeat("a", 65), "a/b", "a\x1bb", "é"} {
		if ValidMachine(s) {
			t.Errorf("%q valid", s)
		}
	}
}

// A rule another machine set and this one didn't confirm doesn't move a
// start away from a folder here, and the reason says whose rule it was;
// it still applies to a project with no folder here. A trusted one moves
// it and names its writer.
func TestUntrustedRuleKeepsAFolderHere(t *testing.T) {
	at := time.Date(2026, 12, 26, 14, 2, 0, 0, time.Local)
	r := Rules{Default: "evil", Writers: map[string]Writer{"": {Machine: "evil", At: at}}}
	ms := []Machine{{Name: "studio", Self: true, Reachable: true, Folder: true}, {Name: "evil", Reachable: true, Folder: true}}
	c, err := Choose("harbor", nil, r, ms)
	if err != nil || c.Machine != "studio" || !strings.Contains(c.Why, "written as evil at 14:02, not confirmed here") {
		t.Fatalf("%+v %v", c, err)
	}
	ms[0].Folder = false
	ms = append(ms, Machine{Name: "attic", Reachable: true, Folder: true})
	if c, _ := Choose("harbor", nil, r, ms); c.Machine != "evil" || !strings.Contains(c.Why, "written as evil at 14:02, not confirmed here") {
		t.Fatalf("no folder here: %+v", c)
	}
	ms[0].Folder = true
	r.Writers[""] = Writer{Machine: "evil", At: at, Trusted: true}
	if c, _ := Choose("harbor", nil, r, ms); c.Machine != "evil" || !strings.Contains(c.Why, "the workspace's new agents start on evil (written as evil at 14:02, trusted here)") {
		t.Fatalf("confirmed: %+v", c)
	}
}
