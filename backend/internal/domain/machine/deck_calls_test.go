package machine

import "testing"

func TestDeckCall(t *testing.T) {
	for _, c := range [][2]string{{"POST", "/v1/agents"}, {"POST", "/v1/restore"}} {
		if !DeckCall(c[0], c[1]) {
			t.Errorf("%s %s refused", c[0], c[1])
		}
	}
	for _, c := range [][2]string{{"GET", "/v1/agents"}, {"POST", "/v1/agents/"}, {"POST", "/v1/agents?x=1"},
		{"POST", "/v1/order"}, {"POST", "/v1/stash"}, {"POST", "/admin/v1/projects/harbor/start"},
		{"POST", "/local/agents"}, {"PUT", "/v1/restore"}, {"POST", "/v1/restore/"}, {"POST", "/v1//agents"}} {
		if DeckCall(c[0], c[1]) {
			t.Errorf("%s %s taken", c[0], c[1])
		}
	}
}

// A call another machine sent runs for the machine it reached only.
func TestGoesOn(t *testing.T) {
	for _, c := range []struct {
		path, body string
		want       bool
	}{
		{"/v1/agents", `{"folder":"/work/shop"}`, false},
		{"/v1/agents", `{"folder":"/work/shop","machine":"attic"}`, false},
		{"/v1/agents", `{"folder":"/work/shop","machine":"Attic"}`, false},
		{"/v1/agents", `{"folder":"/work/shop","machine":"garage"}`, true},
		{"/v1/agents", `not json`, true}, // what this can't read counts as going on
		{"/v1/restore", `{"ids":["k3f9a2@c"],"machine":1}`, true},
		{"/v1/restore", `{"ids":"k3f9a2@c"}`, true},
		{"/v1/agents", `{"folder":"/work/shop","machine":["garage"]}`, true},
		{"/v1/agents", ``, false},
		{"/v1/restore", `{"ids":["k3f9a2"]}`, false},
		{"/v1/restore", `{"ids":["k3f9a2","h0m3l4@g"]}`, true},
		{"/v1/restore", `{}`, false},
		{"/v1/order", `{"machine":"garage"}`, false},
	} {
		if got := GoesOn(c.path, []byte(c.body), "attic"); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.path, c.body, got, c.want)
		}
	}
}

func TestPinHere(t *testing.T) {
	got := string(PinHere("/v1/agents", []byte(`{"project":"harbor"}`), "attic"))
	if got != `{"machine":"attic","project":"harbor"}` {
		t.Errorf("start: %s", got)
	}
	got = string(PinHere("/v1/agents", []byte(`{"project":"harbor","machine":""}`), "attic"))
	if got != `{"machine":"attic","project":"harbor"}` {
		t.Errorf("empty machine: %s", got)
	}
	for _, c := range [][2]string{{"/v1/agents", `not json`}, {"/v1/agents", `[1]`}, {"/v1/agents", ``}, {"/v1/restore", `{"ids":[]}`}} {
		if got := string(PinHere(c[0], []byte(c[1]), "attic")); got != c[1] {
			t.Errorf("%s %s: %s", c[0], c[1], got)
		}
	}
}
