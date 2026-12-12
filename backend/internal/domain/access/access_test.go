package access

import "testing"

func TestScope_Allows(t *testing.T) {
	for _, c := range []struct {
		have, need Scope
		ok         bool
	}{
		{View, View, true}, {View, Act, false}, {View, Admin, false},
		{Act, View, true}, {Act, Act, true}, {Act, Admin, false},
		{Admin, View, true}, {Admin, Act, true}, {Admin, Admin, true},
		{Admin, "", false}, {Admin, "root", false}, {"", View, false},
	} {
		if got := c.have.Allows(c.need); got != c.ok {
			t.Errorf("%q allows %q: %v, want %v", c.have, c.need, got, c.ok)
		}
	}
}

func TestParseScope(t *testing.T) {
	for _, v := range []string{"view", "act", "admin"} {
		if s, err := ParseScope(v); err != nil || string(s) != v {
			t.Errorf("%q: %q, %v", v, s, err)
		}
	}
	if _, err := ParseScope("Admin"); err == nil || err.Error() != "scope must be view, act or admin" {
		t.Errorf("Admin: %v", err)
	}
}

func TestCaller(t *testing.T) {
	for _, c := range []struct {
		name string
		want Caller
	}{
		{"local", Caller{Kind: KindLocal}},
		{"web", Caller{Kind: KindWeb}},
		{"desk-panel", Caller{Kind: KindDevice, Name: "desk-panel"}},
		{"mcp:build bot", Caller{Kind: KindToken, Name: "build bot"}},
		{"mcp:ci/k3f9a2", Caller{Kind: KindToken, Name: "ci", Agent: "k3f9a2"}},
		{"desk-panel@studio", Caller{Kind: KindDevice, Name: "desk-panel", Machine: "studio"}},
		{"local@studio", Caller{Kind: KindLocal, Machine: "studio"}},
		{"web@studio", Caller{Kind: KindWeb, Machine: "studio"}},
		// An MCP name ends at the first slash: a forwarded call keeps its
		// machine in Agent, as the name has always been read.
		{"mcp:ci/k3f9a2@studio", Caller{Kind: KindToken, Name: "ci", Agent: "k3f9a2@studio"}},
		{"mcp:a@b", Caller{Kind: KindToken, Name: "a@b"}},
	} {
		got := ParseCaller(c.name)
		if got != c.want {
			t.Errorf("ParseCaller(%q) = %+v, want %+v", c.name, got, c.want)
		}
		if s := got.String(); s != c.name {
			t.Errorf("String of %q: %q", c.name, s)
		}
	}
	if c := ParseCaller(""); c.Kind != KindLocal || c.String() != "local" {
		t.Errorf(`"": %+v`, c)
	}
	if s := Token("ci", "k3f9a2").At("studio").String(); s != "mcp:ci/k3f9a2@studio" {
		t.Errorf("forwarded token: %q", s)
	}
	if s := Token("ci", "").String(); s != "mcp:ci" {
		t.Errorf("token without agent: %q", s)
	}
}

func TestSurface(t *testing.T) {
	if Network.String() != "network" || Local.String() != "local" || Surface(0).String() != "" {
		t.Error(Network, Local, Surface(0))
	}
}
